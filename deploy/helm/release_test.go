// Package helm holds the checks that tie the Helm chart to the release that publishes it.
package helm

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// releaseJobs parses the release workflow (the staged ci/ copy when there is one) into job name -> the run scripts of its steps.
func releaseJobs(t *testing.T) map[string]string {
	t.Helper()
	var wf struct {
		Jobs map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	// A staged change in ci/ is the one to test; with none staged, the live workflow is.
	path := "../../ci/release.yml"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		path = "../../.github/workflows/release.yml"
	}
	if err := yaml.Unmarshal([]byte(read(t, path)), &wf); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for name, j := range wf.Jobs {
		var b strings.Builder
		for _, s := range j.Steps {
			b.WriteString(s.Run)
		}
		for k, v := range j.Permissions {
			b.WriteString("\npermission " + k + "=" + v)
		}
		out[name] = b.String()
	}
	return out
}

// TestReleasePushesTheImageTheChartPulls: the image job pushes values.yaml's image.repository at the
// tag's version, and the chart job packages the chart with that version as appVersion, which the
// image template falls back to when image.tag is empty.
func TestReleasePushesTheImageTheChartPulls(t *testing.T) {
	var v struct {
		Image struct{ Repository, Tag string } `yaml:"image"`
	}
	if err := yaml.Unmarshal([]byte(read(t, "factory/values.yaml")), &v); err != nil {
		t.Fatal(err)
	}
	if v.Image.Tag != "" {
		t.Errorf("values image.tag = %q; it must stay empty so the chart's appVersion picks the image", v.Image.Tag)
	}
	if !strings.Contains(read(t, "factory/templates/_helpers.tpl"), ".Values.image.tag | default .Chart.AppVersion") {
		t.Error("_helpers.tpl no longer defaults the image tag to .Chart.AppVersion")
	}
	jobs := releaseJobs(t)
	img, chart := jobs["image"], jobs["chart"]
	if img == "" || chart == "" {
		t.Fatalf("release.yml needs image and chart jobs, has %v", keys(jobs))
	}
	for _, want := range []string{
		`ver="${GITHUB_REF_NAME#v}"`, "image=" + v.Image.Repository + "\n", `"$image:$ver"`,
		"docker login ghcr.io", "--push", "permission packages=write",
	} {
		if !strings.Contains(img, want) {
			t.Errorf("image job lacks %q", want)
		}
	}
	for _, want := range []string{
		`ver="${GITHUB_REF_NAME#v}"`, "helm lint deploy/helm/factory",
		`helm package deploy/helm/factory --version "$ver" --app-version "$ver"`,
		"git push origin HEAD:gh-pages", "permission contents=write",
	} {
		if !strings.Contains(chart, want) {
			t.Errorf("chart job lacks %q", want)
		}
	}
	if regexp.MustCompile(`git (push[^\n]*refs/tags|tag )`).MatchString(img + chart) {
		t.Error("the image and chart jobs must never create or push a tag")
	}
}

// TestChartRepoURLIsThePagesSite: the index URL is the repo's GitHub Pages site, which serves gh-pages.
func TestChartRepoURLIsThePagesSite(t *testing.T) {
	chart := releaseJobs(t)["chart"]
	if !strings.Contains(chart, "helm repo index . --url https://kaas-team.github.io/factory") {
		t.Error("chart job must index the gh-pages tree at https://kaas-team.github.io/factory")
	}
	if !strings.Contains(read(t, "../../docs/install.md"), "helm repo add factory https://kaas-team.github.io/factory") {
		t.Error("docs/install.md must give the same Helm repo URL the release indexes")
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
