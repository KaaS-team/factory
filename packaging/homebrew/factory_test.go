package homebrew

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestFormulaTemplateMatchesGoreleaserArchives: every os/arch goreleaser builds has a formula url
// with the archive name its name_template produces, and the formula names no other archive.
func TestFormulaTemplateMatchesGoreleaserArchives(t *testing.T) {
	cfg, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := os.ReadFile("factory.rb.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	nameTmpl := regexp.MustCompile(`name_template: "(factory_[^"]*\.tar\.gz|factory_[^"]*)"`).FindStringSubmatch(string(cfg))
	if nameTmpl == nil {
		t.Fatal("archive name_template not found in .goreleaser.yaml")
	}
	ext := ""
	if strings.Contains(string(cfg), "formats: [tar.gz]") && !strings.HasSuffix(nameTmpl[1], ".tar.gz") {
		ext = ".tar.gz"
	}
	for _, p := range []struct{ os, arch string }{{"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		name := strings.NewReplacer("{{ .Os }}", p.os, "{{ .Arch }}", p.arch).Replace(nameTmpl[1]) + ext
		if !strings.Contains(string(tmpl), "/"+name+`"`) {
			t.Errorf("formula has no url for %s", name)
		}
	}
	if n := len(regexp.MustCompile(`factory_\w+_\w+\.tar\.gz`).FindAllString(string(tmpl), -1)); n != 4 {
		t.Errorf("formula names %d archives, want 4", n)
	}
	if !strings.Contains(string(tmpl), `"version"`) {
		t.Error("formula test block must run factory version")
	}
}

// TestGoreleaserShipsEEArchive: the release builds the ee command into its own archive, and the
// brew formula ships only the open build.
func TestGoreleaserShipsEEArchive(t *testing.T) {
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			ID, Main string
			Flags    []string
		}
		Archives []struct {
			ID           string
			IDs          []string `yaml:"ids"`
			NameTemplate string   `yaml:"name_template"`
		}
		Brews []struct {
			IDs []string `yaml:"ids"`
		}
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	tags := map[string]bool{}
	for _, b := range cfg.Builds {
		if b.Main != "./cmd/factory" {
			t.Errorf("build %s: main %q, want ./cmd/factory", b.ID, b.Main)
		}
		tags[b.ID] = slices.Contains(b.Flags, "-tags=ee")
	}
	if ee, ok := tags["factory-ee"]; !ok || !ee {
		t.Error("no factory-ee build with -tags=ee")
	}
	if open, ok := tags["factory"]; !ok || open {
		t.Error("the factory build must exist without -tags=ee")
	}
	archived := map[string]string{}
	for _, a := range cfg.Archives {
		if len(a.IDs) != 1 {
			t.Errorf("archive %s packs builds %v, want exactly one", a.ID, a.IDs)
			continue
		}
		archived[a.IDs[0]] = a.NameTemplate
	}
	if !strings.HasPrefix(archived["factory-ee"], "factory-ee_") || !strings.HasPrefix(archived["factory"], "factory_") {
		t.Errorf("archive names %v: want factory-ee_ for the ee build and factory_ for the open one", archived)
	}
	for _, b := range cfg.Brews {
		if !slices.Equal(b.IDs, []string{"factory"}) {
			t.Errorf("brew ids %v, want [factory]", b.IDs)
		}
	}
}

// TestGoreleaserBuildsWindows: both builds target windows on amd64 and arm64, and every archive packs
// windows as a zip (tar.gz is not native there). The formula stays darwin and linux only.
func TestGoreleaserBuildsWindows(t *testing.T) {
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			ID     string
			Goos   []string `yaml:"goos"`
			Goarch []string `yaml:"goarch"`
		}
		Archives []struct {
			ID        string
			Overrides []struct {
				Goos    string   `yaml:"goos"`
				Formats []string `yaml:"formats"`
			} `yaml:"format_overrides"`
		}
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, b := range cfg.Builds {
		if !slices.Contains(b.Goos, "windows") || !slices.Contains(b.Goarch, "amd64") || !slices.Contains(b.Goarch, "arm64") {
			t.Errorf("build %s: goos %v goarch %v, want windows on amd64 and arm64", b.ID, b.Goos, b.Goarch)
		}
	}
	for _, a := range cfg.Archives {
		zip := false
		for _, o := range a.Overrides {
			zip = zip || (o.Goos == "windows" && slices.Equal(o.Formats, []string{"zip"}))
		}
		if !zip {
			t.Errorf("archive %s has no windows zip override", a.ID)
		}
	}
}

// TestWindowsBuildsCompile cross-compiles both goreleaser builds for windows, so a unix-only file
// without a windows twin fails the gate and not the release run.
func TestWindowsBuildsCompile(t *testing.T) {
	for _, tags := range []string{"", "ee"} {
		cmd := exec.Command("go", "build", "-tags="+tags, "-o", os.DevNull, "./cmd/factory")
		cmd.Dir = "../.."
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("windows build (tags %q): %v\n%s", tags, err, out)
		}
	}
}
