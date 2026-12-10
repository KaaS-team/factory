package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/pkg/sandbox/egress"
)

// tuneEgress, when set, adjusts the proxy before it serves. Only tests set it, to point name lookup
// and dialling at a local server the public-address rule would otherwise refuse.
var tuneEgress func(*egress.Proxy)

func init() {
	register("egress", egressCmd,
		noTool("starts the proxy that bounds a session's network; an agent must not start or reconfigure its own egress"))
}

func egressCmd() *cobra.Command {
	var listen, caOut string
	cmd := &cobra.Command{
		Use:   "egress",
		Short: "Start the session egress proxy with the egress.allow host allowlist from config",
		Long: "Serves the pkg/sandbox/egress proxy on --listen until interrupted. Only the hosts in the\n" +
			"egress.allow config key may be reached; every other destination, and any non-public address,\n" +
			"is refused with 403. An empty allowlist refuses everything. --ca-out writes the proxy's CA\n" +
			"certificate (PEM, no private key) for the session to trust.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := loadConfig(nil)
			if err != nil {
				return err
			}
			p, err := egressProxy(l.Config.Egress.Allow)
			if err != nil {
				return err
			}
			if caOut != "" {
				if err := os.WriteFile(caOut, p.CA.PEM(), 0o644); err != nil {
					return err
				}
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			allow := strings.Join(l.Config.Egress.Allow, ",")
			if allow == "" {
				allow = "(none: every destination is refused)"
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "egress proxy on %s allow %s\n", ln.Addr(), allow)
			return serveEgress(cmd.Context(), ln, p)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:3128", "address the proxy listens on")
	cmd.Flags().StringVar(&caOut, "ca-out", "", "file to write the proxy CA certificate to (PEM)")
	return cmd
}

// egressProxy builds the proxy for one task allowlist. It holds no secrets, so every allowed host
// is tunnelled untouched.
func egressProxy(allow []string) (*egress.Proxy, error) {
	n, err := egress.TaskAllowlist(allow)
	if err != nil {
		return nil, fmt.Errorf("egress.allow: %w", err)
	}
	secrets, err := egress.NewSecrets(egress.DefaultMinWildcardLabels)
	if err != nil {
		return nil, err
	}
	ca, err := egress.NewCA()
	if err != nil {
		return nil, err
	}
	p := &egress.Proxy{Net: n, Secrets: secrets, CA: ca}
	if tuneEgress != nil {
		tuneEgress(p)
	}
	return p, nil
}

// serveEgress serves p on ln until ctx ends.
func serveEgress(ctx context.Context, ln net.Listener, p *egress.Proxy) error {
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = srv.Close()
		case <-done:
		}
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
