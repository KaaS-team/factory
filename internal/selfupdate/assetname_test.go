package selfupdate

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAssetNameMatchesGoreleaser renders the open build's archive name_template from .goreleaser.yaml
// for every os/arch it builds and fails when AssetName asks for a different file, which would make
// `factory upgrade` look for an archive no release publishes.
func TestAssetNameMatchesGoreleaser(t *testing.T) {
	b, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			ID     string   `yaml:"id"`
			Goos   []string `yaml:"goos"`
			Goarch []string `yaml:"goarch"`
		} `yaml:"builds"`
		Archives []struct {
			ID           string   `yaml:"id"`
			Formats      []string `yaml:"formats"`
			NameTemplate string   `yaml:"name_template"`
		} `yaml:"archives"`
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	tmpl, format := "", ""
	for _, a := range cfg.Archives {
		if a.ID == binaryName {
			tmpl = a.NameTemplate
			if len(a.Formats) != 1 {
				t.Fatalf("archive %s has formats %v; want exactly one", a.ID, a.Formats)
			}
			format = a.Formats[0]
		}
	}
	if tmpl == "" {
		t.Fatalf("no archive with id %q in .goreleaser.yaml", binaryName)
	}
	var goos, goarch []string
	for _, bd := range cfg.Builds {
		if bd.ID == binaryName {
			goos, goarch = bd.Goos, bd.Goarch
		}
	}
	if len(goos) == 0 || len(goarch) == 0 {
		t.Fatalf("no build with id %q and a goos/goarch list in .goreleaser.yaml", binaryName)
	}
	for _, o := range goos {
		for _, a := range goarch {
			name := strings.NewReplacer("{{ .Os }}", o, "{{ .Arch }}", a, "{{ .ProjectName }}", binaryName).Replace(tmpl)
			if strings.Contains(name, "{{") {
				t.Fatalf("name_template %q uses a field this test does not render; extend it", tmpl)
			}
			if want, got := name+"."+format, AssetName(o, a); got != want {
				t.Errorf("AssetName(%s, %s) = %q; goreleaser publishes %q", o, a, got, want)
			}
		}
	}
}
