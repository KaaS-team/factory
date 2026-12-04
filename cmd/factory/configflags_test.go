package main

import (
	"os"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/config"
)

// TestConfigFlagsDocMatchesRun: docs/config.md names the config keys a flag can set. Every key
// `factory run` takes as a flag must be named there, and the doc must not promise `--<key>` for all.
func TestConfigFlagsDocMatchesRun(t *testing.T) {
	doc, err := os.ReadFile("../../docs/config.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), "the flag `--<key>`") {
		t.Fatal("docs/config.md says every key is a flag; only factory run --slots is")
	}
	flags := runCmd().Flags()
	n := 0
	for _, k := range config.Describe() {
		if flags.Lookup(k.Key) == nil {
			continue
		}
		n++
		if !strings.Contains(string(doc), "`factory run --"+k.Key+"`") {
			t.Errorf("factory run --%s sets a config key docs/config.md does not name", k.Key)
		}
	}
	if n == 0 {
		t.Fatal("factory run sets no config key from a flag; the doc's flags line is wrong")
	}
}
