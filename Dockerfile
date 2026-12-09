# One image for `factory serve`, `factory worker run` and `factory worker plane`.
# The build stage runs on the builder's platform and cross-compiles, so a multi-arch push needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" -o /out/factory ./cmd/factory

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/factory /usr/local/bin/factory
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/factory"]
CMD ["--help"]
