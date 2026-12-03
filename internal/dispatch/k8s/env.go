package k8s

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Environment variables FromEnv reads. Tokens come from files, never from a variable's value.
const (
	EnvAPI              = "FACTORY_K8S_API"                // API server URL; in a pod, the in-cluster address
	EnvTokenFile        = "FACTORY_K8S_TOKEN_FILE"         // bearer token file; in a pod, the service account token
	EnvCAFile           = "FACTORY_K8S_CA_FILE"            // API server CA bundle; in a pod, the service account CA
	EnvNamespace        = "FACTORY_K8S_NAMESPACE"          // default "factory-runs"
	EnvRuntimeURL       = "FACTORY_K8S_RUNTIME_URL"        // sandbox runtime URL; "{name}" becomes the sandbox name
	EnvRuntimeTokenFile = "FACTORY_K8S_RUNTIME_TOKEN_FILE" // runtime bearer token file
	EnvImage            = "FACTORY_K8S_IMAGE"              // image for a repo without environment.toml
	EnvSecrets          = "FACTORY_K8S_SECRETS"            // comma list of variables environment.toml may ask for
	EnvProxyURL         = "FACTORY_K8S_PROXY_URL"          // egress proxy; with it, FACTORY_K8S_PROXY_CIDR is required
	EnvProxyCIDR        = "FACTORY_K8S_PROXY_CIDR"
)

// serviceAccount is where Kubernetes mounts a pod's credentials.
const serviceAccount = "/var/run/secrets/kubernetes.io/serviceaccount/"

// FromEnv builds a Config from getenv, reading token and CA files with readFile. Inside a pod
// (KUBERNETES_SERVICE_HOST set) the API, token and CA default to the pod's service account.
// The caller sets Source and MaxConcurrent.
func FromEnv(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	var c Config
	api, tokenFile, caFile := getenv(EnvAPI), getenv(EnvTokenFile), getenv(EnvCAFile)
	if host := getenv("KUBERNETES_SERVICE_HOST"); host != "" {
		if api == "" {
			api = "https://" + net.JoinHostPort(host, getenv("KUBERNETES_SERVICE_PORT"))
		}
		if tokenFile == "" {
			tokenFile = serviceAccount + "token"
		}
		if caFile == "" {
			caFile = serviceAccount + "ca.crt"
		}
	}
	rt := getenv(EnvRuntimeURL)
	if api == "" || rt == "" {
		return c, fmt.Errorf("dispatcher k8s: set %s and %s (the API defaults to in-cluster inside a pod)", EnvAPI, EnvRuntimeURL)
	}
	c.APIURL, c.Namespace, c.DefaultImage = api, getenv(EnvNamespace), getenv(EnvImage)
	c.RuntimeURL = func(name string) string { return strings.ReplaceAll(rt, "{name}", name) }
	var err error
	if c.Token, err = readToken(readFile, tokenFile); err != nil {
		return c, err
	}
	if c.RuntimeToken, err = readToken(readFile, getenv(EnvRuntimeTokenFile)); err != nil {
		return c, err
	}
	if caFile != "" {
		pem, err := readFile(caFile)
		if err != nil {
			return c, fmt.Errorf("dispatcher k8s: CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return c, fmt.Errorf("dispatcher k8s: CA file %s holds no certificate", caFile)
		}
		c.HTTP = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	}
	allowed := map[string]bool{}
	for _, n := range strings.Split(getenv(EnvSecrets), ",") {
		if n = strings.TrimSpace(n); n != "" {
			allowed[n] = true
		}
	}
	// Only names the operator allowed reach a sandbox, whatever environment.toml asks for.
	c.Secrets = func(n string) (string, bool) {
		if !allowed[n] {
			return "", false
		}
		v := getenv(n)
		return v, v != ""
	}
	if c.ProxyURL = getenv(EnvProxyURL); c.ProxyURL != "" {
		if c.ProxyCIDR = getenv(EnvProxyCIDR); c.ProxyCIDR == "" {
			return c, fmt.Errorf("dispatcher k8s: %s needs %s", EnvProxyURL, EnvProxyCIDR)
		}
		if c.ProxyPort, err = proxyPort(c.ProxyURL); err != nil {
			return c, err
		}
	}
	return c, nil
}

func readToken(readFile func(string) ([]byte, error), path string) (string, error) {
	if path == "" {
		return "", nil
	}
	b, err := readFile(path)
	if err != nil {
		return "", fmt.Errorf("dispatcher k8s: token file: %w", err)
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", fmt.Errorf("dispatcher k8s: token file %s is empty", path)
	}
	return tok, nil
}

// proxyPort is the port of a proxy URL such as http://proxy:3128.
func proxyPort(u string) (int, error) {
	pu, err := url.Parse(u)
	if err == nil {
		if n, err := strconv.Atoi(pu.Port()); err == nil && n > 0 && n < 65536 {
			return n, nil
		}
	}
	return 0, errors.New("dispatcher k8s: " + EnvProxyURL + " must name a port, for example http://proxy:3128")
}
