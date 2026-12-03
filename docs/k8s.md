# The k8s dispatcher

`dispatcher: k8s` runs each session in a sandbox on a Kubernetes cluster. `factory init --dispatcher k8s`
writes it, and `factory doctor` checks the variables below with the same code `factory run` uses.

The dispatcher reads only environment variables, never `.factory/factory.yaml`. Tokens are read from
files; a variable never holds a token's value. Inside a pod (`KUBERNETES_SERVICE_HOST` set), the API,
token and CA default to the pod's service account.

| Variable | Required | Meaning |
|---|---|---|
| `FACTORY_K8S_API` | yes, outside a pod | API server URL. In a pod it defaults to the in-cluster address. |
| `FACTORY_K8S_TOKEN_FILE` | no | File holding the API bearer token. In a pod it defaults to the service account token. |
| `FACTORY_K8S_CA_FILE` | no | API server CA bundle (PEM). In a pod it defaults to the service account CA. |
| `FACTORY_K8S_NAMESPACE` | no | Namespace sandboxes run in. Default `factory-runs`. |
| `FACTORY_K8S_RUNTIME_URL` | yes | Sandbox runtime URL. `{name}` becomes the sandbox name, for example `http://{name}.runs.svc:8080`. |
| `FACTORY_K8S_RUNTIME_TOKEN_FILE` | no | File holding the runtime bearer token. |
| `FACTORY_K8S_IMAGE` | no | Image for a repo with no `environment.toml`. |
| `FACTORY_K8S_SECRETS` | no | Comma list of variable names an `environment.toml` may ask for. A name not listed never reaches a sandbox. |
| `FACTORY_K8S_PROXY_URL` | no | Egress proxy, with a port, for example `http://proxy:3128`. Needs `FACTORY_K8S_PROXY_CIDR`. |
| `FACTORY_K8S_PROXY_CIDR` | with the proxy | CIDR the proxy is reached at. The sandbox NetworkPolicy allows egress only to it, on the proxy port. |

`docs/k8s_test.go` fails when a `FACTORY_K8S_*` variable the dispatcher reads is missing from this
table, when the table names one it does not read, or when setting one stops `factory` loading its config.
