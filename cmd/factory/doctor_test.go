package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBin writes an executable shell script named name into dir.
func fakeBin(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// doctorEnv gives a working directory and a PATH holding only the named fake tools.
func doctorEnv(t *testing.T, tools map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	for n, s := range tools {
		fakeBin(t, bin, n, s)
	}
	t.Setenv("PATH", bin)
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ANTHROPIC_") {
			t.Setenv(k, "")
			_ = os.Unsetenv(k)
		}
	}
}

func TestDoctor(t *testing.T) {
	all := map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0"}
	without := func(name string) map[string]string {
		m := map[string]string{}
		for k, v := range all {
			if k != name {
				m[k] = v
			}
		}
		return m
	}
	with := func(name string) map[string]string {
		m := map[string]string{name: "exit 0"}
		for k, v := range all {
			m[k] = v
		}
		return m
	}
	ghOut := map[string]string{"git": "exit 0", "gh": "exit 1", "claude": "exit 0", "go": "exit 0"}
	for _, tc := range []struct {
		name  string
		tools map[string]string
		env   map[string]string
		want  string // substring of output
		fail  bool
	}{
		{"all present", all, nil, "pass\tgit", false},
		{"git missing", without("git"), nil, "fail\tgit\tgit not found", true},
		{"gh missing", without("gh"), nil, "fail\tgh\tgh not found", true},
		{"gh logged out", ghOut, nil, "fail\tgh\tgh is not logged in", true},
		{"claude missing", without("claude"), nil, "fail\tclaude\tclaude not found", true},
		{"go missing only warns", without("go"), nil, "warn\tgo", false},
		{"config does not load", all, map[string]string{"FACTORY_SLOTS": "many"}, "fail\tconfig", true},
		{"k8s dispatcher unset", all, map[string]string{"FACTORY_DISPATCHER": "k8s", "KUBERNETES_SERVICE_HOST": "", "FACTORY_K8S_API": "", "FACTORY_K8S_RUNTIME_URL": ""}, "fail\tdispatcher\tdispatcher k8s: set FACTORY_K8S_API", true},
		{"k8s dispatcher set", all, map[string]string{"FACTORY_DISPATCHER": "k8s", "KUBERNETES_SERVICE_HOST": "", "FACTORY_K8S_API": "https://k8s.test", "FACTORY_K8S_RUNTIME_URL": "http://{name}.runs.test"}, "pass\tdispatcher\tk8s API https://k8s.test", false},
		{"agents detected", with("gemini"), nil, "pass\tagents\tinstalled: claude, gemini", false},
		{"configured agent installed", with("gemini"), map[string]string{"FACTORY_AGENTS": "claude,gemini"}, "pass\tagents", false},
		{"configured agent missing", all, map[string]string{"FACTORY_AGENTS": "claude,codex"}, "fail\tagents\tinstalled: claude; configured but not on PATH: codex (codex)", true},
		{"configured agent unknown", all, map[string]string{"FACTORY_AGENTS": "claude,aider"}, "fail\tagents\tinstalled: claude; unknown: aider", true},
		{"ANTHROPIC_API_KEY set", all, map[string]string{"ANTHROPIC_API_KEY": "x"}, "ANTHROPIC_API_KEY set", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doctorEnv(t, tc.tools)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			out, _, err := runCLI(t, "doctor")
			if !strings.Contains(out, tc.want) {
				t.Fatalf("output lacks %q:\n%s", tc.want, out)
			}
			if tc.fail != (err != nil) {
				t.Fatalf("fail = %v, err = %v", tc.fail, err)
			}
			if tc.fail && !strings.Contains(out, "\tfix: ") {
				t.Fatalf("failing row has no fix line:\n%s", out)
			}
		})
	}
}

func TestDoctorAllGreenHasNoFailRows(t *testing.T) {
	doctorEnv(t, map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0", "auditor": "exit 0"})
	out, _, err := runCLI(t, "doctor")
	if err != nil || strings.Contains(out, "fail") || strings.Contains(out, "warn") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

// TestDoctorDispatcherPrerequisite: the configured dispatcher's prerequisite is a fail row (spec 'doctor').
func TestDoctorDispatcherPrerequisite(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dispatcher string
		tools      map[string]string
		env        map[string]string
		wantFail   string
	}{
		{"local with claude", "local", map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0"}, nil, ""},
		{"local without claude", "local", map[string]string{"git": "exit 0", "gh": "exit 0", "go": "exit 0"}, nil, "dispatcher"},
		{"fire with routine", "fire", map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0"}, map[string]string{"CLAUDE_ROUTINE_ID": "rt_1"}, ""},
		{"fire without routine", "fire", map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0"}, map[string]string{"CLAUDE_ROUTINE_ID": ""}, "dispatcher"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doctorEnv(t, tc.tools)
			t.Setenv("FACTORY_DISPATCHER", tc.dispatcher)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var got *checkRow
			for _, r := range runChecks() {
				if r.Name == "dispatcher" {
					r := r
					got = &r
				}
			}
			if got == nil {
				t.Fatal("no dispatcher row")
			}
			if (tc.wantFail != "") != (got.Status == statusFail) {
				t.Fatalf("row = %+v, wantFail %q", got, tc.wantFail)
			}
		})
	}
}

// TestDoctorWorkflowsLoad: doctor loads every file in .factory/workflows and fails naming the one that does not.
func TestDoctorWorkflowsLoad(t *testing.T) {
	doctorEnv(t, map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0", "auditor": "exit 0"})
	if out, _, err := runCLI(t, "doctor"); err != nil || strings.Contains(out, "workflows") {
		t.Fatalf("no workflows dir: err = %v\n%s", err, out)
	}
	dir := filepath.Join(".factory", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.yml"), []byte("- not a map\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLI(t, "doctor")
	if err == nil || !strings.Contains(out, "fail\tworkflows\tbroken.yml") {
		t.Fatalf("err = %v, want a failing workflows row naming broken.yml:\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(dir, "broken.yml")); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "doctor"); err != nil || !strings.Contains(out, "pass\tworkflows\t0 load") {
		t.Fatalf("empty dir: err = %v\n%s", err, out)
	}
}

// gh auth status rejects some working tokens; a token that can call the API passes the gh check.
func TestDoctorGhTokenFallback(t *testing.T) {
	for _, tc := range []struct {
		name, script, token string
		fail                bool
	}{
		{"token works for the API", `[ "$1" = auth ] && exit 1; exit 0`, "tok", false},
		{"token rejected by the API", "exit 1", "tok", true},
		{"no token", `[ "$1" = auth ] && exit 1; exit 0`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doctorEnv(t, map[string]string{"git": "exit 0", "gh": tc.script, "claude": "exit 0", "go": "exit 0"})
			t.Setenv("GH_TOKEN", tc.token)
			t.Setenv("GITHUB_TOKEN", "")
			out, _, err := runCLI(t, "doctor")
			if tc.fail != strings.Contains(out, "fail\tgh") || tc.fail != (err != nil) {
				t.Fatalf("fail = %v, err = %v, out:\n%s", tc.fail, err, out)
			}
		})
	}
}

func TestCIDriftCheck(t *testing.T) {
	root := t.TempDir()
	if r := ciDriftCheck(root); r.Status != statusPass {
		t.Fatalf("no ci/ dir: %+v", r)
	}
	for rel, body := range map[string]string{"ci/ci.yml": "new\n", ".github/workflows/ci.yml": "old\n"} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := ciDriftCheck(root)
	if r.Status != statusWarn || !strings.Contains(r.Detail, "ci.yml (differs)") || !strings.Contains(r.Fix, "ci/ci.yml") {
		t.Fatalf("drifted: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(root, ".github/workflows/ci.yml"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = ciDriftCheck(root)
	if r.Status != statusWarn || !strings.Contains(r.Detail, "ci.yml (left behind)") || r.Fix != "delete ci/ci.yml" {
		t.Fatalf("after copy, ci/ copy left behind: %+v", r)
	}
	if err := os.Remove(filepath.Join(root, "ci/ci.yml")); err != nil {
		t.Fatal(err)
	}
	if r := ciDriftCheck(root); r.Status != statusPass {
		t.Fatalf("after copy and delete: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(root, "ci/apply.yml"), []byte("name: apply\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ciDriftCheck(root); r.Status != statusWarn || !strings.Contains(r.Fix, `add a "# cidrift: new" line to ci/apply.yml`) {
		t.Fatalf("not live, no note: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(root, "ci/apply.yml"), []byte("# cidrift: new\nname: apply\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ciDriftCheck(root); r.Status != statusPass {
		t.Fatalf("new with note: %+v", r)
	}
}

func TestDoctorReportsCIDrift(t *testing.T) {
	doctorEnv(t, map[string]string{"git": "exit 0", "gh": "exit 0", "claude": "exit 0", "go": "exit 0", "auditor": "exit 0"})
	if err := os.MkdirAll("ci", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("ci/ci.yml", []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLI(t, "doctor")
	if err != nil || !strings.Contains(out, "warn\tci-drift\tci.yml (not live)") {
		t.Fatalf("err %v, output:\n%s", err, out)
	}
}

// TestDoctorChecksAuditor: first-run --dry-run fails without the auditor binary, so doctor names it
// and its install command before the user gets that far.
func TestDoctorChecksAuditor(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, r := range runChecks() {
		if r.Name == "auditor" {
			if r.Status != statusWarn || !strings.Contains(r.Fix, "install it with") {
				t.Fatalf("row = %+v", r)
			}
			return
		}
	}
	t.Fatal("no auditor row")
}
