package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/meter"
	"github.com/KaaS-team/factory/internal/reconcile"
	"github.com/KaaS-team/factory/internal/store"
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

// trackerQueue stands in for the tracker's own merge queue: its Run lands everything queued, which is
// what `factory run` did at its merge step before the landing policy sat in front of it.
type trackerQueue struct {
	mu     sync.Mutex
	queued []mergeq.Entry
	ran    bool
}

func (q *trackerQueue) Enqueue(_ context.Context, id api.TicketID, _ int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queued = append(q.queued, mergeq.Entry{ID: string(id)})
	return nil
}

func (q *trackerQueue) Queued(context.Context) ([]mergeq.Entry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]mergeq.Entry(nil), q.queued...), nil
}

func (q *trackerQueue) Run(context.Context) (mergeq.Report, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ran = true
	var rep mergeq.Report
	for _, e := range q.queued {
		rep.Landed = append(rep.Landed, e.ID)
	}
	q.queued = nil
	return rep, nil
}

// TestRun_MergeStepRunsFactoryMergeInEveryMode walks a `factory run` loop with one ticket from
// dispatch to its merge step under each landing.mode and checks the step is a `factory merge` round:
// off lands nothing and runs no hook, trial runs landing.test_cmd and lands nothing, confident lands
// with landing.land_cmd and then the revert watch reverts a red main, and a hard limit hands the
// ticket to a human. The tracker's own queue never runs.
func TestRun_MergeStepRunsFactoryMergeInEveryMode(t *testing.T) {
	type mode struct {
		name    string
		landing func(test, land, ci, revert string) config.Landing
		files   []string
		// phase is where the merge step leaves the ticket; trackerQueue keeps no phase, so done means queued.
		phase  api.Phase
		tested bool
		landed bool
		out    []string
	}
	confident := func(test, land, ci, revert string) config.Landing {
		return config.Landing{Mode: "confident", Autopilot: "dev", Threshold: 0, Denied: []string{"infra/**"},
			TestCmd: test, LandCmd: land, RevertWatch: true, CICmd: ci, RevertCmd: revert, WatchWindow: time.Minute}
	}
	for _, m := range []mode{
		{name: "off", landing: func(test, land, _, _ string) config.Landing {
			return config.Landing{Mode: "off", TestCmd: test, LandCmd: land}
		}, phase: api.PhaseDone, out: []string{"hold\ta\tmerge mode is off\n"}},
		{name: "trial", landing: func(test, land, _, _ string) config.Landing {
			return config.Landing{Mode: "trial", Autopilot: "stage", TestCmd: test, LandCmd: land}
		}, phase: api.PhaseDone, tested: true, out: []string{"trial\ta\t", "tested\ta\n", "would-land\ta\n"}},
		{name: "confident", landing: confident, phase: api.PhaseMerged, tested: true, landed: true,
			out: []string{"land\ta\t\n", "landed\ta\tsha-factory/a-a1\n", "watch\treverted\tred\trev-sha-factory/a-a1\n"}},
		{name: "confident-no-diff", landing: confident, files: []string{}, phase: api.PhaseDone,
			out: []string{"hold\ta\tno observed branch and diff files\n"}},
		{name: "confident-denied", landing: confident, files: []string{"infra/prod.tf"}, phase: api.PhaseNeedsHuman,
			out: []string{"reject\ta\tinfra/prod.tf is under the denied path infra/**\n"}},
	} {
		t.Run(m.name, func(t *testing.T) {
			ctx := context.Background()
			test, tested := marker(t, "test", "true")
			land, landed := marker(t, "land", `echo "sha-$FACTORY_MERGE_BRANCHES"`)
			l := m.landing(test, land, `echo red`, `echo "rev-$FACTORY_MERGE_SHA"`)
			tr := porttest.NewTracker(api.Ticket{ID: "a", Repo: "r", Title: "t a", Body: "## Acceptance\n- AC-1: it works\n"})
			obs := porttest.NewObserver()
			inner := &trackerQueue{}
			var out bytes.Buffer
			q, err := newLandingQueue(inner, obs.Latest, l, &out, &sync.WaitGroup{})
			if err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			c, err := core.New(core.Deps{Tracker: tr, Dispatcher: porttest.NewDispatcher(1), Observer: obs, Store: st,
				Meter: meter.New(meter.Budgets{}, time.Now), Queue: q, Clock: core.RealClock{}},
				core.Config{Reconcile: reconcile.Config{Tick: time.Minute}, EventBuffer: 64})
			if err != nil {
				t.Fatal(err)
			}
			c.Tick(ctx) // dispatch
			if tr.Phases["a"] != api.PhaseRunning && tr.Phases["a"] != api.PhaseClaimed {
				t.Fatalf("after dispatch a is %s", tr.Phases["a"])
			}
			green := true
			files := m.files
			if files == nil {
				files = []string{"app/a.go"}
			}
			obs.Set(api.Observation{Ticket: "a", Attempt: 1, Branch: "factory/a-a1", HasReport: true, PR: 7,
				ChecksGreen: &green, DiffFiles: files, LastPush: time.Now()})
			c.Tick(ctx) // the report is in: the ticket reaches the merge step
			q.watches.Wait()

			if inner.ran {
				t.Error("the tracker's queue ran; the merge step must be a factory merge round")
			}
			if got := tr.Phases["a"]; got != m.phase {
				t.Errorf("phase = %s, want %s\nout:\n%s", got, m.phase, out.String())
			}
			if tested() != m.tested {
				t.Errorf("landing.test_cmd ran = %v, want %v", tested(), m.tested)
			}
			if landed() != m.landed {
				t.Errorf("landing.land_cmd ran = %v, want %v", landed(), m.landed)
			}
			for _, want := range m.out {
				if !strings.Contains(out.String(), want) {
					t.Errorf("out lacks %q:\n%s", want, out.String())
				}
			}
		})
	}
}

// TestRun_LandingConfigRefusedAtStart: a run refuses a mode missing its hook, and a line limit it
// cannot enforce, before the loop starts.
func TestRun_LandingConfigRefusedAtStart(t *testing.T) {
	latest := porttest.NewObserver().Latest
	for _, c := range []struct {
		l    config.Landing
		want string
	}{
		{config.Landing{Mode: "trial"}, "needs landing.test_cmd"},
		{config.Landing{Mode: "confident", TestCmd: "true", LandCmd: "echo s", MaxLines: 10}, "landing.max_lines is not supported"},
	} {
		if _, err := newLandingQueue(&trackerQueue{}, latest, c.l, io.Discard, &sync.WaitGroup{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want %q", c.l, err, c.want)
		}
	}
	if _, err := newLandingQueue(&trackerQueue{}, latest, config.Landing{Mode: "off", MaxLines: 10}, io.Discard, &sync.WaitGroup{}); err != nil {
		t.Errorf("mode off with a line limit: %v", err)
	}
}
