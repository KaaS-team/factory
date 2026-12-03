package docs

import (
	"regexp"
	"slices"
	"testing"

	"github.com/KaaS-team/factory/internal/config"
)

// TestK8sDocListsEveryVariable fails when a FACTORY_K8S_* variable the k8s dispatcher reads is missing
// from the docs/k8s.md table, when the table lists one it does not read, or when setting one makes the
// config env layer refuse it as an unknown key.
func TestK8sDocListsEveryVariable(t *testing.T) {
	name := regexp.MustCompile(`FACTORY_K8S_[A-Z_]+`)
	var code []string
	for _, n := range name.FindAllString(read(t, "../internal/dispatch/k8s/env.go"), -1) {
		if !slices.Contains(code, n) {
			code = append(code, n)
		}
	}
	if len(code) == 0 {
		t.Fatal("found no FACTORY_K8S_ variable in internal/dispatch/k8s/env.go")
	}
	var doc []string
	for _, m := range regexp.MustCompile("(?m)^\\| `(FACTORY_K8S_[A-Z_]+)` \\|").FindAllStringSubmatch(read(t, "k8s.md"), -1) {
		doc = append(doc, m[1])
	}
	for _, n := range code {
		if !slices.Contains(doc, n) {
			t.Errorf("docs/k8s.md does not list %s", n)
		}
		if _, err := config.Load(config.Sources{Env: []string{n + "=x"}}); err != nil {
			t.Errorf("config does not load with %s set: %v", n, err)
		}
	}
	for _, n := range doc {
		if !slices.Contains(code, n) {
			t.Errorf("docs/k8s.md lists %s, which the k8s dispatcher does not read", n)
		}
	}
}
