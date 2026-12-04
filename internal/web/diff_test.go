package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
)

const sampleDiff = `diff --git a/internal/retry.go b/internal/retry.go
index 1111111..2222222 100644
--- a/internal/retry.go
+++ b/internal/retry.go
@@ -10,4 +10,5 @@ func Do() {
 	for {
-		call()
+		if err := call(); err != nil {
+			token := "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
 	}
diff --git a/old.txt b/old.txt
deleted file mode 100644
--- a/old.txt
+++ /dev/null
@@ -1,1 +0,0 @@
-gone
diff --git a/docs/new.md b/docs/new.md
new file mode 100644
--- /dev/null
+++ b/docs/new.md
@@ -0,0 +1,2 @@
+# New
+--- not a header
\ No newline at end of file
`

// reviewFleet serves a diff and, when approver is set, records approvals.
type reviewFleet struct {
	*fleet
	diff     string
	diffErr  error
	approved []api.TicketID
}

func (f *reviewFleet) Diff(context.Context, api.TicketID) (string, error) { return f.diff, f.diffErr }

type approverFleet struct{ *reviewFleet }

func (f approverFleet) Approve(_ context.Context, id api.TicketID) error {
	f.approved = append(f.approved, id)
	return nil
}

func TestParseDiff(t *testing.T) {
	files, truncated := parseDiff(sampleDiff)
	if truncated {
		t.Error("truncated")
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if want := []string{"internal/retry.go", "old.txt", "docs/new.md"}; !slices.Equal(paths, want) {
		t.Fatalf("paths %v, want %v", paths, want)
	}
	if f := files[0]; f.Add != 2 || f.Del != 1 || len(f.Lines) != 6 {
		t.Errorf("retry.go: +%d -%d %d lines", f.Add, f.Del, len(f.Lines))
	}
	got := files[0].Lines
	if got[1].Kind != "ctx" || got[1].Old != 10 || got[1].New != 10 || got[1].Field != "c:10:internal/retry.go" {
		t.Errorf("context line %+v", got[1])
	}
	if got[2].Kind != "del" || got[2].Old != 11 || got[2].Field != "" {
		t.Errorf("removed line %+v", got[2])
	}
	if got[3].Kind != "add" || got[3].New != 11 || got[4].New != 12 || got[5].New != 13 {
		t.Errorf("new side numbering %+v", got[3:])
	}
	if strings.Contains(got[4].Text, "ghp_abcdef") {
		t.Errorf("secret not redacted: %q", got[4].Text)
	}
	if nf := files[2]; nf.Add != 2 || nf.Lines[2].Text != "--- not a header" {
		t.Errorf("new file %+v", nf)
	}
	big := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -0,0 +1,30000 @@\n" + strings.Repeat("+x\n", maxDiffLines+5)
	if files, truncated := parseDiff(big); !truncated || len(files[0].Lines) != maxDiffLines {
		t.Errorf("big diff: truncated=%v lines=%d", truncated, len(files[0].Lines))
	}
}

func TestDiffPage(t *testing.T) {
	f := &reviewFleet{fleet: newFleet(t), diff: sampleDiff}
	h := enterprise(f)
	body := call(t, h, "GET", "/runs/101/diff", "member", nil).Body.String()
	for _, want := range []string{"internal/retry.go", "docs/new.md", `name="c:12:internal/retry.go"`, `value="request_changes"`, `value="approve"`, `action="/runs/101/review"`} {
		if !strings.Contains(body, want) {
			t.Errorf("member page lacks %q", want)
		}
	}
	if strings.Contains(body, "ghp_abcdef") || strings.Contains(body, "cloud-runner.internal") {
		t.Error("the page leaks a secret or the dispatcher host")
	}
	if m := inlineScript.FindString(body); m != "" {
		t.Errorf("inline %q", m)
	}
	viewer := call(t, h, "GET", "/runs/101/diff", "viewer", nil).Body.String()
	if strings.Contains(viewer, "<textarea") || strings.Contains(viewer, `value="approve"`) || !strings.Contains(viewer, "not review it") {
		t.Error("a viewer can review")
	}
	bot := call(t, h, "GET", "/runs/101/diff", "bot", nil).Body.String()
	if !strings.Contains(bot, `value="request_changes"`) || strings.Contains(bot, `value="approve"`) {
		t.Error("a bot is offered approve, or not offered request changes")
	}
	if run := call(t, h, "GET", "/runs/101", "viewer", nil).Body.String(); !strings.Contains(run, `href="/runs/101/diff"`) {
		t.Error("the run page does not link the review")
	}
	plain := call(t, enterprise(newFleet(t)), "GET", "/runs/101/diff", "member", nil).Body.String()
	if !strings.Contains(plain, "does not serve diffs") {
		t.Error("no-diff state missing")
	}
	f.diffErr = errors.New("git exploded at runner-7.internal")
	failed := call(t, h, "GET", "/runs/101/diff", "member", nil).Body.String()
	if !strings.Contains(failed, "Diff unavailable") || strings.Contains(failed, "runner-7") {
		t.Error("diff error state missing or leaks the cause")
	}
}

func TestReviewCommentsSteerTheAgent(t *testing.T) {
	f := &reviewFleet{fleet: newFleet(t), diff: sampleDiff}
	h := enterprise(f)
	form := url.Values{
		"verdict":                {"request_changes"},
		"summary":                {" Close. "},
		"c:12:internal/retry.go": {"Do not hard-code a token."},
		"c:1:docs/new.md":        {"Give it a title."},
		"c:10:internal/retry.go": {"  "},
	}
	rec := call(t, h, "POST", "/runs/101/review", "member", form)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/runs/101/diff?done=changes" {
		t.Fatalf("review: %d %q\n%s", rec.Code, loc, rec.Body)
	}
	want := "steer 101: Review: changes requested. Address each comment, then push.\n\nClose." +
		"\n\ndocs/new.md:1\n  Give it a title.\n\ninternal/retry.go:12\n  Do not hard-code a token."
	if got := f.Calls(); !slices.Equal(got, []string{want}) {
		t.Fatalf("calls %q\nwant %q", got, want)
	}
	if body := call(t, h, "GET", "/runs/101/diff?done=changes", "member", nil).Body.String(); !strings.Contains(body, "sent to the agent") {
		t.Error("no confirmation")
	}
}

func TestReviewRefusals(t *testing.T) {
	f := &reviewFleet{fleet: newFleet(t), diff: sampleDiff}
	h := enterprise(f)
	cases := []struct {
		name  string
		path  string
		token string
		form  url.Values
		code  int
	}{
		{"line not in diff", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}, "c:99:internal/retry.go": {"x"}}, 400},
		{"removed line", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}, "c:1:old.txt": {"x"}}, 400},
		{"bad field", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}, "c:x:a": {"x"}}, 400},
		{"empty", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}}, 400},
		{"unknown verdict", "/runs/101/review", "member", url.Values{"verdict": {"merge"}, "summary": {"x"}}, 400},
		{"too long", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}, "summary": {strings.Repeat("x", 4001)}}, 400},
		{"bot approves", "/runs/101/review", "bot", url.Values{"verdict": {"approve"}}, 403},
		{"merged run", "/runs/105/review", "member", url.Values{"verdict": {"request_changes"}, "summary": {"x"}}, 409},
		{"ready run", "/runs/201/review", "member", url.Values{"verdict": {"request_changes"}, "summary": {"x"}}, 409},
		{"other repo", "/runs/101/review", "web-only", url.Values{"verdict": {"request_changes"}, "summary": {"x"}}, 404},
	}
	for _, c := range cases {
		if rec := call(t, h, "POST", c.path, c.token, c.form); rec.Code != c.code {
			t.Errorf("%s: %d, want %d\n%s", c.name, rec.Code, c.code, rec.Body)
		}
	}
	if len(f.Calls()) != 0 {
		t.Errorf("a refused review was sent: %v", f.Calls())
	}
	plain := newFleet(t)
	if rec := call(t, enterprise(plain), "POST", "/runs/101/review", "member", url.Values{"verdict": {"request_changes"}, "c:1:a": {"x"}}); rec.Code != 400 || len(plain.Calls()) != 0 {
		t.Errorf("a line comment without a diff: %d %v", rec.Code, plain.Calls())
	}
}

func TestReviewApprove(t *testing.T) {
	f := &reviewFleet{fleet: newFleet(t), diff: sampleDiff}
	rec := call(t, enterprise(f), "POST", "/runs/101/review", "member", url.Values{"verdict": {"approve"}})
	if loc := rec.Header().Get("Location"); loc != "/runs/101/diff?done=approved" {
		t.Fatalf("approve: %d %q", rec.Code, loc)
	}
	if got := f.Calls(); !slices.Equal(got, []string{"steer 101: Review: approved."}) {
		t.Errorf("calls %q", got)
	}
	a := approverFleet{&reviewFleet{fleet: newFleet(t), diff: sampleDiff}}
	rec = call(t, enterprise(a), "POST", "/runs/101/review", "member", url.Values{"verdict": {"approve"}, "summary": {"Ship it."}})
	if loc := rec.Header().Get("Location"); loc != "/runs/101/diff?done=approved-recorded" || !slices.Equal(a.approved, []api.TicketID{"101"}) {
		t.Errorf("recorded approve: %q %v", loc, a.approved)
	}
	if body := call(t, enterprise(a), "GET", "/runs/101/diff?done=approved-recorded", "member", nil).Body.String(); !strings.Contains(body, "Approved and recorded") {
		t.Error("no confirmation")
	}
}
