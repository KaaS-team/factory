package review

import (
	"context"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/agent"
)

// fakeAgent is an agent.Agent that records each request and answers with a fixed reply.
type fakeAgent struct {
	name  string
	reply string
	got   *[]agent.Request
}

func (f fakeAgent) Name() string                     { return f.name }
func (f fakeAgent) Binary() string                   { return f.name }
func (f fakeAgent) Capabilities() agent.Capabilities { return agent.Capabilities{} }
func (f fakeAgent) Run(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	*f.got = append(*f.got, req)
	return agent.Result{SessionID: "s", Text: f.reply}, nil
}

func TestOtherFamily(t *testing.T) {
	for _, tc := range []struct {
		builder   string
		installed []string
		want      string // "" means an error
	}{
		{"claude", []string{"claude", "codex", "gemini"}, "codex"},
		{"claude", []string{"claude", "opencode", "gemini"}, "gemini"}, // opencode has no fixed family
		{"codex", []string{"codex-acp", "claude"}, "claude"},           // codex-acp is the same family
		{"codex", []string{"gemini", "claude"}, "claude"},              // a non-Claude builder gets claude first
		{"gemini", []string{"codex", "claude"}, "claude"},
		{"gemini", []string{"gemini"}, ""},
		{"opencode", []string{"claude", "codex"}, ""}, // an unknown builder family is refused
	} {
		f, err := OtherFamily(tc.builder, tc.installed)
		switch {
		case tc.want == "" && err == nil:
			t.Errorf("OtherFamily(%s, %v) = %s, want an error", tc.builder, tc.installed, f.Agent.Name())
		case tc.want != "" && (err != nil || f.Agent.Name() != tc.want):
			t.Errorf("OtherFamily(%s, %v) = %v, %v; want %s", tc.builder, tc.installed, f.Agent, err, tc.want)
		}
	}
}

// TestSecondReviewerIsAFreshSession: the second reviewer runs in the check's worktree as a new,
// read-only session, and its finding merges with the first reviewer's by citation.
func TestSecondReviewerIsAFreshSession(t *testing.T) {
	dir := repo(t)
	const finding = `[{"kind":"style","file":"a.go","line":3,"quote":"var Staged = 1","message":"m","confidence":0.6}]`
	var wt string
	first := agentFunc(func(_ context.Context, d, _ string) (string, error) { wt = d; return finding, nil })
	var got []agent.Request
	second := Fresh{Agent: fakeAgent{name: "codex", reply: finding, got: &got}}
	rs, err := Runner{Repo: dir, Source: fakeSource{{Name: "c"}}, Agent: first, Second: second}.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Resume != "" || got[0].Permission != agent.PermRead || got[0].Dir != wt || !strings.Contains(got[0].Prompt, "## Rule: c") {
		t.Fatalf("second reviewer requests = %+v (worktree %s)", got, wt)
	}
	if fs := rs[0].Findings; len(fs) != 1 || fs[0].Source != "primary+second" || fs[0].Confidence < 0.69 {
		t.Fatalf("findings = %+v, dropped = %+v", fs, rs[0].Dropped)
	}
}
