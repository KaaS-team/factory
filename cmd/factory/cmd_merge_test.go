package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeChanges(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "changes.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const greenApproved = `[
 {"id":"a","branch":"fa","files":["x/a.go"],"lines":5,"confidence":0.95,"ci":"green","approved":true},
 {"id":"b","branch":"fb","files":["y/b.go"],"lines":5,"confidence":0.95,"ci":"green","approved":true}
]`

// marker returns a hook that records its run in a file, and a func reporting whether it ran.
func marker(t *testing.T, name, then string) (string, func() bool) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	return "touch " + p + "; " + then, func() bool { _, err := os.Stat(p); return err == nil }
}

// TestMerge_DefaultModeOffRunsNoHook: with no landing.mode set, every change is held and no hook runs.
func TestMerge_DefaultModeOffRunsNoHook(t *testing.T) {
	test, ran := marker(t, "test", "true")
	out, _, err := runCLI(t, "merge", "--changes", writeChanges(t, greenApproved), "--landing.test_cmd", test)
	if err != nil {
		t.Fatal(err)
	}
	if want := "hold\ta\tmerge mode is off\nhold\tb\tmerge mode is off\n"; out != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
	if ran() {
		t.Fatal("mode off ran landing.test_cmd")
	}
}

// TestMerge_TrialTestsStackedPrefixesAndLandsNothing: trial runs the gate on each stacked prefix,
// reports what would land and never calls landing.land_cmd.
func TestMerge_TrialTestsStackedPrefixesAndLandsNothing(t *testing.T) {
	land, landed := marker(t, "land", "echo sha1")
	out, _, err := runCLI(t, "merge", "--changes", writeChanges(t, greenApproved), "--landing.mode", "trial",
		"--landing.test_cmd", "true", "--landing.land_cmd", land)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"trial\ta\t", "trial\tb\t", "tested\ta\n", "tested\ta,b\n", "would-land\ta,b\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
	if landed() || strings.Contains(out, "landed\t") {
		t.Fatalf("trial landed something:\n%s", out)
	}
}

// TestMerge_ConfidentLandsGreenPrefixEjectsCulpritAndKeepsLimits: a hard limit rejects a change, the
// stacked prefix that turns red ejects its last change, the green prefix lands, and the revert watch
// stays off because landing.revert_watch is not set.
func TestMerge_ConfidentLandsGreenPrefixEjectsCulpritAndKeepsLimits(t *testing.T) {
	changes := writeChanges(t, `[
 {"id":"a","branch":"fa","files":["x/a.go"],"lines":5,"confidence":0.95,"ci":"green","approved":true},
 {"id":"big","branch":"fbig","files":["x/1.go","x/2.go","x/3.go"],"lines":5,"confidence":0.95,"ci":"green","approved":true},
 {"id":"secret","branch":"fs","files":["infra/prod.tf"],"lines":1,"confidence":0.99,"ci":"green","approved":true},
 {"id":"bad","branch":"fbad","files":["y/b.go"],"lines":5,"confidence":0.95,"ci":"green","approved":true},
 {"id":"low","branch":"flow","files":["z/c.go"],"lines":5,"confidence":0.5,"ci":"green","approved":true},
 {"id":"wait","branch":"fw","files":["z/d.go"],"lines":5,"confidence":0.95,"ci":"pending","approved":true}
]`)
	ci, ciRan := marker(t, "ci", "echo red")
	out, _, err := runCLI(t, "merge", "--changes", changes, "--landing.mode", "confident",
		"--landing.max_files", "2", "--landing.denied", "infra/**",
		"--landing.test_cmd", `case "$FACTORY_MERGE_IDS" in *bad*) exit 1;; esac`,
		"--landing.land_cmd", `echo "sha-$FACTORY_MERGE_BRANCHES"`, "--landing.ci_cmd", ci, "--landing.revert_cmd", "echo rev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"land\ta\t\n",
		"reject\tbig\t3 files is over the limit of 2\n",
		"reject\tsecret\tinfra/prod.tf is under the denied path infra/**\n",
		"land\tbad\t\n",
		"hold\tlow\tconfidence 0.50 is under 0.90\n",
		"wait\twait\tprod waits for green CI\n",
		"tested\ta,bad\n",
		"landed\ta\tsha-fa\n",
		"ejected\tbad\n",
		"watch\toff\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
	if ciRan() {
		t.Fatal("the revert watch ran without landing.revert_watch")
	}
}

// TestMerge_RevertWatchRevertsARedMain: with landing.revert_watch on, a red main after the landing
// is reverted by landing.revert_cmd.
func TestMerge_RevertWatchRevertsARedMain(t *testing.T) {
	out, _, err := runCLI(t, "merge", "--changes", writeChanges(t, greenApproved), "--landing.mode", "confident",
		"--landing.test_cmd", "true", "--landing.land_cmd", "echo sha1", "--landing.revert_watch", "true",
		"--landing.ci_cmd", `test "$FACTORY_MERGE_SHA" = sha1 && echo red`, "--landing.revert_cmd", `echo "rev-$FACTORY_MERGE_SHA"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "landed\ta,b\tsha1\n") || !strings.Contains(out, "watch\treverted\tred\trev-sha1\n") {
		t.Fatalf("out:\n%s", out)
	}
}

// TestMerge_ModeNeedsItsHooks: a mode that tests or lands refuses to start without the hook it needs.
func TestMerge_ModeNeedsItsHooks(t *testing.T) {
	changes := writeChanges(t, greenApproved)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--landing.mode", "trial"}, "needs landing.test_cmd"},
		{[]string{"--landing.mode", "confident", "--landing.test_cmd", "true"}, "needs landing.land_cmd"},
		{[]string{"--landing.mode", "confident", "--landing.test_cmd", "true", "--landing.land_cmd", "echo s", "--landing.revert_watch", "true"}, "needs landing.ci_cmd"},
		{[]string{"--landing.mode", "yolo"}, "want off, trial or confident"},
	} {
		_, _, err := runCLI(t, append([]string{"merge", "--changes", changes}, c.args...)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: err = %v, want %q", c.args, err, c.want)
		}
	}
}
