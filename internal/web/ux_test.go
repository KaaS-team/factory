package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/notify"
)

// Every attention kind has an inbox title, a board badge and an urgency, so a new kind cannot land
// unsorted or unlabelled.
func TestEveryKindHasLabelsAndUrgency(t *testing.T) {
	kinds := []attention.Kind{attention.PlanApproval, attention.ExternalFailure, attention.BudgetStop, attention.PolicyRefusal,
		attention.ReviewDisagreement, attention.MergeApproval, attention.MissingProof}
	for _, m := range []map[attention.Kind]string{kindTitle, kindBadge} {
		if len(m) != len(kinds) {
			t.Errorf("label map has %d kinds, want %d", len(m), len(kinds))
		}
	}
	if len(urgency) != len(kinds) {
		t.Errorf("urgency has %d kinds, want %d", len(urgency), len(kinds))
	}
	for _, k := range kinds {
		if kindTitle[k] == "" || kindBadge[k] == "" {
			t.Errorf("%s has no title or badge", k)
		}
		if _, ok := urgency[k]; !ok {
			t.Errorf("%s has no urgency", k)
		}
	}
}

func TestByUrgency(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	items := []attention.Item{
		{ID: "plan-old", Kind: attention.PlanApproval, Created: t0},
		{ID: "merge", Kind: attention.MergeApproval, Created: t0.Add(time.Hour)},
		{ID: "odd", Kind: "something_new", Created: t0},
		{ID: "budget-new", Kind: attention.BudgetStop, Created: t0.Add(3 * time.Hour)},
		{ID: "fail-old", Kind: attention.ExternalFailure, Created: t0.Add(2 * time.Hour)},
		{ID: "proof", Kind: attention.MissingProof, Created: t0},
	}
	byUrgency(items)
	var got []string
	for _, it := range items {
		got = append(got, it.ID)
	}
	want := []string{"fail-old", "budget-new", "proof", "merge", "plan-old", "odd"}
	if !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

// The fleet raises the plan approval first and the failure second; the inbox shows the failure first.
func TestInboxMostUrgentFirst(t *testing.T) {
	body := call(t, enterprise(newFleet(t)), "GET", "/attention", "member", nil).Body.String()
	fail, plan := strings.Index(body, `id="item-a2"`), strings.Index(body, `id="item-a1"`)
	if fail < 0 || plan < 0 || fail > plan {
		t.Errorf("failure a2 at %d, plan a1 at %d: the failure must come first", fail, plan)
	}
	if !strings.Contains(body, "Most urgent first") {
		t.Error("the inbox does not say how it is ordered")
	}
}

func TestBoardListToggleAndDeepLinks(t *testing.T) {
	h := enterprise(newFleet(t))
	board := call(t, h, "GET", "/", "viewer", nil).Body.String()
	list := call(t, h, "GET", "/?view=list", "viewer", nil).Body.String()
	full := call(t, h, "GET", "/?view=list&full=1", "viewer", nil).Body.String()
	inboxFull := call(t, h, "GET", "/attention?full=1", "viewer", nil).Body.String()
	for name, c := range map[string]struct {
		body string
		want []string
		not  []string
	}{
		"board": {board, []string{`data-view="board"`, `href="?view=board" aria-current="page"`, `id="run-101"`, `class="ui-nav"`, "/static/keys.js", "<kbd>J</kbd>"}, []string{"full=1"}},
		"list":  {list, []string{`data-view="list"`, `href="?view=list" aria-current="page"`, `id="run-201"`}, []string{`data-view="board"`}},
		"full":  {full, []string{`data-view="list"`, `href="?view=board&full=1"`, `href="?view=list&full=1" aria-current="page"`, "fw-full"}, []string{`class="ui-nav"`}},
		"inbox": {inboxFull, []string{`id="item-a1"`, `href="#item-a1"`, "fw-full"}, []string{`class="ui-nav"`}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.body, w) {
				t.Errorf("%s lacks %s", name, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(c.body, n) {
				t.Errorf("%s has %s", name, n)
			}
		}
	}
}

// cardHTML is the markup of one board card, from its id to the end of its list item.
func cardHTML(t *testing.T, body, id string) string {
	t.Helper()
	i := strings.Index(body, `id="run-`+id+`"`)
	if i < 0 {
		t.Fatalf("no card %s", id)
	}
	j := strings.Index(body[i:], "</li>\n")
	return body[i : i+j]
}

// Each card shows its proof: a pushed branch, and a badge per open attention item on its ticket.
func TestEvidenceBadges(t *testing.T) {
	body := call(t, enterprise(newFleet(t)), "GET", "/", "viewer", nil).Body.String()
	for id, want := range map[string]string{
		"101": `<span class="ui-chip" data-status="pass">Pushed</span>`,
		"102": `<span class="ui-chip" data-status="fail">Blocked</span>`,
		"201": `<span class="ui-chip" data-status="wait">Plan waiting</span>`,
	} {
		c := cardHTML(t, body, id)
		if !strings.Contains(c, `aria-label="Evidence"`) || !strings.Contains(c, want) {
			t.Errorf("card %s lacks %s:\n%s", id, want, c)
		}
	}
	if c := cardHTML(t, body, "201"); strings.Contains(c, "Pushed") {
		t.Errorf("a ready ticket shows a push:\n%s", c)
	}
}

// The inbox offers each item's actions as buttons, the same set the chat digest lists and the same
// set `factory attention resolve` accepts, so a decision reads the same on every surface.
func TestInboxChatParity(t *testing.T) {
	f := newFleet(t)
	body := call(t, enterprise(f), "GET", "/attention", "member", nil).Body.String()
	items, err := f.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	digest := attention.Digest(items)
	for _, it := range items {
		i := strings.Index(body, `id="item-`+it.ID+`"`)
		if i < 0 {
			t.Fatalf("no item %s on the inbox", it.ID)
		}
		j := strings.Index(body[i:], "</li>")
		li := body[i : i+j]
		var acts []string
		for _, a := range it.Actions {
			acts = append(acts, string(a))
			if !strings.Contains(li, `value="`+string(a)+`"`) {
				t.Errorf("%s has no %s button", it.ID, a)
			}
		}
		if n := strings.Count(li, `name="action"`); n != len(it.Actions) {
			t.Errorf("%s shows %d buttons, the item allows %d", it.ID, n, len(it.Actions))
		}
		if !strings.Contains(digest, "["+strings.Join(acts, "/")+"]") {
			t.Errorf("the chat digest does not list %v for %s:\n%s", acts, it.ID, digest)
		}
		if cli := "factory attention resolve " + it.ID + " " + strings.Join(acts, "|"); !strings.Contains(li, cli) {
			t.Errorf("%s lacks %q", it.ID, cli)
		}
	}
}

// slackButtons posts a real approval message through notify.Slack and returns its buttons as
// text to style, the way a person sees them in chat.
func slackButtons(t *testing.T) map[string]string {
	t.Helper()
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got, _ = io.ReadAll(r.Body) }))
	defer srv.Close()
	m := notify.Message{Kind: "merge_approval", Title: "Merge to approve", Approval: &notify.Approval{Item: "a1", Repo: "acme/api", PR: 7, SHA: "abc"}}
	if err := (notify.Slack{WebhookURL: srv.URL, TokenKey: []byte("k")}).Notify(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Blocks []struct {
			Elements []struct {
				Style string `json:"style"`
				Text  struct {
					Text string `json:"text"`
				} `json:"text"`
			} `json:"elements"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(got, &msg); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, b := range msg.Blocks {
		for _, e := range b.Elements {
			out[e.Text.Text] = e.Style
		}
	}
	return out
}

// An approval reads the same in chat and on the web: the same two buttons, same words, same look.
func TestApprovalButtonsMatchChat(t *testing.T) {
	chat := slackButtons(t)
	if len(chat) != 2 {
		t.Fatalf("chat buttons %v, want Approve and Reject", chat)
	}
	for _, a := range []attention.Action{attention.Approve, attention.Reject} {
		style, ok := chat[actionLabel[a]]
		if !ok {
			t.Errorf("the web says %q; chat has %v", actionLabel[a], chat)
		}
		if style != actionVariant[a] {
			t.Errorf("%s: chat style %q, web variant %q", a, style, actionVariant[a])
		}
	}
}
