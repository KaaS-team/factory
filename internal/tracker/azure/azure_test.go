package azure_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/tracker/azure"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

var _ api.Tracker = (*azure.Tracker)(nil)

const pat = "ado-test-pat"

var basic = "Basic " + base64.StdEncoding.EncodeToString([]byte(":"+pat))

type logged struct{ Method, Path, Query, ContentType, Body string }

type fItem struct {
	ID, Rev      int
	Title, State string
	Desc, Tags   string
	Comments     []map[string]any
}

// fakeADO is a stateful Azure DevOps Boards for project "Shop App" in org acme, answering in the
// shapes of the recorded fixtures in testdata. Like the real WIQL, CONTAINS on tags matches a
// substring, so the adapter's exact-tag check is exercised.
type fakeADO struct {
	mu        sync.Mutex
	srv       *httptest.Server
	items     []*fItem
	log       []logged
	commentID int
}

var (
	base       = "/acme/Shop%20App/_apis/wit"
	itemRoute  = regexp.MustCompile(`^/acme/Shop%20App/_apis/wit/(?i:workitems)(?:/(\d+))?(?:/comments(?:/(\d+))?)?$`)
	containsRe = regexp.MustCompile(`\[System\.Tags\] CONTAINS '((?:[^']|'')*)'`)
	notInRe    = regexp.MustCompile(`NOT IN \(([^)]*)\)`)
	quotedRe   = regexp.MustCompile(`'((?:[^']|'')*)'`)
)

func newFake(t *testing.T, items ...*fItem) *fakeADO {
	t.Helper()
	f := &fakeADO{items: items, commentID: 3000}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeADO) view(i *fItem) map[string]any {
	fields := map[string]any{"System.Id": i.ID, "System.Title": i.Title, "System.State": i.State,
		"System.CreatedDate": fmt.Sprintf("2026-11-%02dT09:15:00.123Z", i.ID%28+1)}
	if i.Desc != "" {
		fields["System.Description"] = i.Desc
	}
	if i.Tags != "" {
		fields["System.Tags"] = i.Tags
	}
	return map[string]any{"id": i.ID, "rev": i.Rev, "fields": fields}
}

func (f *fakeADO) find(id string) *fItem {
	for _, i := range f.items {
		if strconv.Itoa(i.ID) == id {
			return i
		}
	}
	return nil
}

func unquote(s string) string { return strings.ReplaceAll(s, "''", "'") }

func (f *fakeADO) wiql(q string) []any {
	var closed []string
	if m := notInRe.FindStringSubmatch(q); m != nil {
		for _, c := range quotedRe.FindAllStringSubmatch(m[1], -1) {
			closed = append(closed, unquote(c[1]))
		}
	}
	out := []any{}
	for _, i := range f.items {
		if slices.Contains(closed, i.State) {
			continue
		}
		for _, c := range containsRe.FindAllStringSubmatch(q, -1) {
			if strings.Contains(strings.ToLower(i.Tags), strings.ToLower(unquote(c[1]))) {
				out = append(out, map[string]any{"id": i.ID})
				break
			}
		}
	}
	return out
}

func (f *fakeADO) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	f.log = append(f.log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type"), string(raw)})
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Authorization") != basic {
		reply(401, map[string]any{"message": "TF400813: not authorized"})
		return
	}
	q := r.URL.Query()
	if r.URL.EscapedPath() == base+"/wiql" && r.Method == "POST" {
		var in struct{ Query string }
		_ = json.Unmarshal(raw, &in)
		reply(200, map[string]any{"queryType": "flat", "workItems": f.wiql(in.Query)})
		return
	}
	m := itemRoute.FindStringSubmatch(r.URL.EscapedPath())
	if m == nil {
		reply(404, map[string]any{"message": "unrouted " + r.URL.Path})
		return
	}
	if m[1] == "" {
		out := []any{}
		for _, id := range strings.Split(q.Get("ids"), ",") {
			if i := f.find(id); i != nil {
				out = append(out, f.view(i))
			}
		}
		reply(200, map[string]any{"count": len(out), "value": out})
		return
	}
	i := f.find(m[1])
	if i == nil {
		reply(404, map[string]any{"message": fmt.Sprintf("TF401232: Work item %s does not exist", m[1])})
		return
	}
	comments := strings.Contains(strings.ToLower(r.URL.Path), "/comments")
	switch {
	case !comments && r.Method == "GET":
		reply(200, f.view(i))
	case !comments && r.Method == "PATCH":
		var ops []struct {
			Op, Path string
			Value    any
		}
		_ = json.Unmarshal(raw, &ops)
		for _, o := range ops {
			switch {
			case o.Op == "test" && o.Path == "/rev" && o.Value != float64(i.Rev):
				reply(412, map[string]any{"message": "TF26071: the work item has been updated"})
				return
			case o.Op == "add" && o.Path == "/fields/System.Tags":
				i.Tags = o.Value.(string)
			}
		}
		i.Rev++
		reply(200, f.view(i))
	case comments && r.Method == "GET":
		reply(200, map[string]any{"totalCount": len(i.Comments), "count": len(i.Comments), "comments": i.Comments})
	case comments && r.Method == "POST":
		var in struct{ Text string }
		_ = json.Unmarshal(raw, &in)
		f.commentID++
		c := map[string]any{"workItemId": i.ID, "id": f.commentID, "version": 1, "text": in.Text}
		i.Comments = append(i.Comments, c)
		reply(200, c)
	case comments && r.Method == "PATCH":
		var in struct{ Text string }
		_ = json.Unmarshal(raw, &in)
		for _, c := range i.Comments {
			if fmt.Sprint(c["id"]) == m[2] {
				c["text"] = in.Text
				reply(200, c)
				return
			}
		}
		reply(404, map[string]any{"message": "comment not found"})
	default:
		reply(405, map[string]any{"message": "method not allowed"})
	}
}

func trackerAt(t *testing.T, url string, mut func(*azure.Config)) *azure.Tracker {
	t.Helper()
	cfg := azure.Config{
		OrgURL: url + "/acme", Project: "Shop App", TokenEnv: "ADO_TEST_TOKEN",
		Getenv: func(k string) string {
			if k == "ADO_TEST_TOKEN" {
				return pat
			}
			return ""
		},
		Client: &vendorkit.Client{Sleep: func(context.Context, time.Duration) error { return nil }, MaxRetries: 1},
	}
	if mut != nil {
		mut(&cfg)
	}
	tr, err := azure.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		f := newFake(t,
			&fItem{ID: 1, Rev: 1, Title: "Ready one", State: "New", Tags: "bug; factory:ready"},
			&fItem{ID: 2, Rev: 1, Title: "Backlog", State: "New", Tags: "bug"},
			&fItem{ID: 3, Rev: 1, Title: "Closed", State: "Closed", Tags: "factory:ready"})
		return trackertest.Fixture{
			Tracker: trackerAt(t, f.srv.URL, nil), Ready: "1", Other: "2", Missing: "99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, c := range f.find(string(id)).Comments {
					out = append(out, c["text"].(string))
				}
				return out
			},
		}
	})
}

// replay serves recorded fixtures by route and logs every request.
func replay(t *testing.T, routes map[string]string) (*httptest.Server, *[]logged) {
	t.Helper()
	var log []logged
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		log = append(log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-Type"), string(raw)})
		mu.Unlock()
		file, ok := routes[r.Method+" "+strings.TrimPrefix(r.URL.EscapedPath(), base)]
		if !ok || r.Header.Get("Authorization") != basic {
			w.WriteHeader(418)
			return
		}
		body, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &log
}

// The recorded WIQL and work items answers map to tickets: HTML description to text, tags to
// labels, and a longer tag that WIQL CONTAINS also matched is dropped.
func TestReadyFromFixture(t *testing.T) {
	srv, log := replay(t, map[string]string{"POST /wiql": "wiql.json", "GET /workitems": "workitems.json"})
	got, err := trackerAt(t, srv.URL, nil).Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Ticket{{ID: "7", Title: "Checkout fails on an empty cart", Body: "Steps:\n1. Empty the cart & press checkout",
		Labels: []string{"bug", "factory:ready"}, CreatedAt: time.Date(2026, 11, 2, 9, 15, 0, 123e6, time.UTC)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Ready() =\n %+v\nwant\n %+v", got, want)
	}
	var in struct{ Query string }
	_ = json.Unmarshal([]byte((*log)[0].Body), &in)
	wantQ := "SELECT [System.Id] FROM WorkItems WHERE [System.TeamProject] = @project AND ([System.Tags] CONTAINS 'factory:ready')" +
		" AND [System.State] NOT IN ('Closed', 'Done', 'Removed') ORDER BY [System.CreatedDate] ASC"
	if in.Query != wantQ || (*log)[0].Query != "api-version=7.1" {
		t.Fatalf("wiql = %q ?%s", in.Query, (*log)[0].Query)
	}
	if q := (*log)[1].Query; !strings.Contains(q, "ids=7%2C9") || !strings.Contains(q, "api-version=7.1") {
		t.Fatalf("work items query = %s", q)
	}
}

// A quote in a configured tag is doubled, so it cannot end the WIQL string.
func TestWIQLQuoting(t *testing.T) {
	srv, log := replay(t, map[string]string{"POST /wiql": "wiql.json", "GET /workitems": "workitems.json"})
	tr := trackerAt(t, srv.URL, func(c *azure.Config) { c.ReadyTag = "x' OR 1=1 OR 'y" })
	if _, err := tr.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*log)[0].Body, `CONTAINS 'x'' OR 1=1 OR ''y'`) {
		t.Fatalf("wiql body = %s", (*log)[0].Body)
	}
}

// The recorded comments answer is read for the spend ledger; a comment without a sealed footer is
// never taken for the ledger.
func TestSpendFromFixture(t *testing.T) {
	srv, log := replay(t, map[string]string{"GET /workItems/7/comments": "comments.json"})
	b, err := trackerAt(t, srv.URL, nil).SpendComment(context.Background(), "7")
	if err != nil || b != "" {
		t.Fatalf("SpendComment = %q, %v", b, err)
	}
	if q := (*log)[0].Query; !strings.Contains(q, "api-version=7.1-preview.4") {
		t.Fatalf("comments query = %s", q)
	}
}

// SetPhase is one JSON Patch that tests the revision, swaps factory tags and keeps the rest; a
// work item changed since the read is refused rather than overwritten.
func TestSetPhasePatch(t *testing.T) {
	f := newFake(t, &fItem{ID: 5, Rev: 3, Title: "x", State: "Active", Tags: "bug; factory:ready; Factory:Needs-Human"})
	tr := trackerAt(t, f.srv.URL, nil)
	if err := tr.SetPhase(context.Background(), "5", api.PhaseClaimed); err != nil {
		t.Fatal(err)
	}
	last := f.log[len(f.log)-1]
	want := `[{"op":"test","path":"/rev","value":3},{"op":"add","path":"/fields/System.Tags","value":"bug; factory:building"}]`
	if last.Method != "PATCH" || last.ContentType != "application/json-patch+json" || last.Body != want {
		t.Fatalf("patch = %s %s %s", last.Method, last.ContentType, last.Body)
	}
	n := len(f.log)
	if err := tr.SetPhase(context.Background(), "5", api.PhaseRunning); err != nil || len(f.log) != n+1 {
		t.Fatalf("same tag again: err %v, %d requests, want 1 read", err, len(f.log)-n)
	}
	if err := tr.SetPhase(context.Background(), "5", api.Phase("bogus")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown phase err = %v", err)
	}
}

func TestSetPhaseRefusesStaleRevision(t *testing.T) {
	f := newFake(t, &fItem{ID: 5, Rev: 3, Title: "x", State: "Active", Tags: "factory:ready"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" { // someone else edited the item between the read and the write
			f.mu.Lock()
			f.items[0].Rev++
			f.mu.Unlock()
		}
		f.serve(w, r)
	}))
	t.Cleanup(srv.Close)
	err := trackerAt(t, srv.URL, nil).SetPhase(context.Background(), "5", api.PhaseClaimed)
	if err == nil || !strings.Contains(err.Error(), "412") || f.items[0].Tags != "factory:ready" {
		t.Fatalf("err = %v, tags = %q", err, f.items[0].Tags)
	}
}

// Comments go out as markdown on the preview comments API; a marker comment is sealed.
func TestMarkerCommentIsSealed(t *testing.T) {
	f := newFake(t, &fItem{ID: 1, Rev: 1, Title: "x", State: "New"})
	body := "plan ready\n<!-- factory:plan -->"
	if err := trackerAt(t, f.srv.URL, nil).Comment(marker.Allow(context.Background()), "1", body); err != nil {
		t.Fatal(err)
	}
	last := f.log[len(f.log)-1]
	if last.Path != base+"/workItems/1/comments" || !strings.Contains(last.Query, "format=markdown") || !strings.Contains(last.Query, "api-version=7.1-preview.4") {
		t.Fatalf("comment request = %+v", last)
	}
	stored := f.items[0].Comments[0]["text"].(string)
	if got, ok := vendorkit.DecodeBody(stored, vendorkit.HMACSeal(pat), "comment"); !ok || got != body {
		t.Fatalf("stored %q decodes to %q, %v", stored, got, ok)
	}
}

func TestErrors(t *testing.T) {
	f := newFake(t)
	tr := trackerAt(t, f.srv.URL, nil)
	if _, err := tr.Get(context.Background(), "8"); err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), pat) {
		t.Fatalf("missing item err = %v", err)
	}
	for _, id := range []api.TicketID{"ENG-1", "0", ""} {
		if _, err := tr.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "not a work item id") {
			t.Fatalf("Get(%q) err = %v", id, err)
		}
	}
	if len(f.log) != 1 {
		t.Fatalf("%d requests, want 1", len(f.log))
	}
	noTok, _ := azure.New(azure.Config{OrgURL: "https://dev.azure.com/a", Project: "p", TokenEnv: "ADO_UNSET", Getenv: func(string) string { return "" }})
	if _, err := noTok.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "ADO_UNSET") {
		t.Fatalf("unset token err = %v", err)
	}
	for _, c := range []azure.Config{{Project: "p", TokenEnv: "X"}, {OrgURL: "u", TokenEnv: "X"}, {OrgURL: "u", Project: "p"}} {
		if _, err := azure.New(c); err == nil {
			t.Fatalf("New(%+v) accepted", c)
		}
	}
}

// Active is one WIQL query over the active tags; with none mapped it makes no request.
func TestActive(t *testing.T) {
	f := newFake(t,
		&fItem{ID: 1, Rev: 1, Title: "a", State: "Active", Tags: "factory:building"},
		&fItem{ID: 2, Rev: 1, Title: "b", State: "Active", Tags: "factory:in-review"})
	got, err := trackerAt(t, f.srv.URL, nil).Active(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("Active() = %+v, %v", got, err)
	}
	n := len(f.log)
	none := trackerAt(t, f.srv.URL, func(c *azure.Config) { c.Phases = map[api.Phase]string{api.PhaseReady: "factory:ready"} })
	if got, err := none.Active(context.Background()); err != nil || got != nil || len(f.log) != n {
		t.Fatalf("Active() with no active tag = %v, %v, %d requests", got, err, len(f.log)-n)
	}
}
