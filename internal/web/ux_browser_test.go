package web

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/KaaS-team/factory/internal/browsercheck"
)

// browser starts headless Chrome against the local-mode app on the sample fleet. It skips when the
// host has no Chrome, so the check runs wherever Chrome is installed (CI runners and cloud sessions).
func browser(t *testing.T) (context.Context, string) {
	t.Helper()
	bin, err := browsercheck.LookChrome(exec.LookPath)
	if err != nil {
		if p := "/opt/pw-browsers/chromium/chrome-linux/chrome"; fileExists(p) {
			bin = p
		} else {
			t.Skip("no Chrome on this host")
		}
	}
	srv := httptest.NewServer(Handler(newFleet(t), Options{AllowActions: true}))
	t.Cleanup(srv.Close)
	actx, cancelA := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(bin), chromedp.NoSandbox, chromedp.UserDataDir(t.TempDir()))...)
	ctx, cancelB := chromedp.NewContext(actx)
	ctx, cancelT := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(func() { cancelT(); cancelB(); cancelA() })
	if err := chromedp.Do(ctx, chromedp.Navigate("about:blank")); err != nil { // start Chrome once; tabs share it
		t.Fatal(err)
	}
	return ctx, srv.URL
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// The board, the list view and the inbox fit 1280 px and 400 px with no sideways scroll, the list
// view is one column, ?full=1 drops the nav and uses the width, and each page is saved as a
// screenshot (to $FACTORY_SCREENSHOTS when set, for the PR).
func TestScreensAt1280And400(t *testing.T) {
	ctx, base := browser(t)
	out := os.Getenv("FACTORY_SCREENSHOTS")
	if out == "" {
		out = t.TempDir()
	}
	pages := []struct{ name, path string }{{"board", "/"}, {"list", "/?view=list"}, {"inbox", "/attention"}, {"board-full", "/?full=1"}}
	for _, w := range []int64{1280, 400} {
		for _, p := range pages {
			m := shoot(ctx, t, base+p.path, filepath.Join(out, fmt.Sprintf("%s-%d.jpg", p.name, w)), w)
			if m.Overflow {
				t.Errorf("%s at %d px scrolls sideways", p.name, w)
			}
			if m.Items == 0 {
				t.Errorf("%s at %d px has no item to move to", p.name, w)
			}
			if p.name == "list" && m.ColumnsX != 1 {
				t.Errorf("list at %d px lays sections in %d columns, want 1", w, m.ColumnsX)
			}
			if p.name == "board-full" && (m.Nav || m.MainWidth < float64(w)*0.9) {
				t.Errorf("full at %d px: nav %v, main %.0f px wide", w, m.Nav, m.MainWidth)
			}
		}
	}
}

// metrics is what shoot measures on a page.
type metrics struct {
	Overflow  bool    `json:"overflow"`
	Items     int     `json:"items"`
	ColumnsX  int     `json:"columnsX"` // distinct left edges of the board sections
	Nav       bool    `json:"nav"`
	MainWidth float64 `json:"mainWidth"`
}

const measure = `(function(){
  var xs = {};
  document.querySelectorAll(".fw-col").forEach(function(c){ xs[Math.round(c.getBoundingClientRect().left)] = 1; });
  return {
    overflow: document.documentElement.scrollWidth > window.innerWidth,
    items: document.querySelectorAll("[data-nav-item]").length,
    columnsX: Object.keys(xs).length,
    nav: !!document.querySelector(".ui-nav"),
    mainWidth: document.querySelector("main").getBoundingClientRect().width
  };
})()`

// shoot opens url in its own tab at width w, measures it and saves a screenshot to file. The tab
// closes on return: each page holds a live stream open, and Chrome allows six connections to a host.
func shoot(ctx context.Context, t *testing.T, url, file string, w int64) metrics {
	t.Helper()
	ctx, closeTab := chromedp.NewContext(ctx)
	defer closeTab()
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(w, 900), chromedp.Navigate(url), chromedp.WaitVisible(chromedp.CSS("main"))); err != nil {
		t.Fatalf("%s at %d: %v", url, w, err)
	}
	m, err := chromedp.Run(ctx, chromedp.Evaluate[metrics](measure))
	if err != nil {
		t.Fatal(err)
	}
	shot, err := chromedp.Run(ctx, chromedp.FullScreenshot(90))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, shot, 0o644); err != nil {
		t.Fatal(err)
	}
	return m
}

// J moves focus to the next item, K to the previous one, and typing in a field does not move it.
func TestJAndKMoveFocus(t *testing.T) {
	ctx, base := browser(t)
	focused := func() string {
		id, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(function(){var a=document.activeElement;var i=a&&a.closest("[data-nav-item]");return i?i.id:"";})()`))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	press := func(k string) {
		if err := chromedp.Do(ctx, chromedp.KeyEvent(k)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		path        string
		first, next string
	}{
		{"/", "run-201", "run-104"},
		{"/?view=list", "run-102", "run-201"},
		{"/attention", "item-a2", "item-a1"},
	} {
		if err := chromedp.Do(ctx, chromedp.Navigate(base+c.path), chromedp.WaitVisible(chromedp.CSS("main"))); err != nil {
			t.Fatal(err)
		}
		press("j")
		if got := focused(); got != c.first {
			t.Errorf("%s: j focused %q, want %q", c.path, got, c.first)
		}
		press("j")
		if got := focused(); got != c.next {
			t.Errorf("%s: j j focused %q, want %q", c.path, got, c.next)
		}
		press("k")
		if got := focused(); got != c.first {
			t.Errorf("%s: j j k focused %q, want %q", c.path, got, c.first)
		}
	}
	// A key typed into the steer field on a run page stays in the field.
	field := chromedp.CSS("textarea")
	if err := chromedp.Do(ctx, chromedp.Navigate(base+"/runs/101"), chromedp.WaitVisible(field), chromedp.Focus(field), chromedp.KeyEvent("jk")); err != nil {
		t.Fatal(err)
	}
	val, err := chromedp.Run(ctx, chromedp.Value(field))
	if err != nil {
		t.Fatal(err)
	}
	if val != "jk" {
		t.Errorf("typing j and k into a field gave %q", val)
	}
}

// In a browser the observe page puts each would-be run and the human outcome on one row, and fits
// 1280 px and 400 px with no sideways scroll of the page.
func TestObservePageInBrowser(t *testing.T) {
	ctx, base := browser(t)
	type row struct {
		Factory  string  `json:"factory"`
		Human    string  `json:"human"`
		Same     bool    `json:"same"`
		Overflow bool    `json:"overflow"`
		Rows     int     `json:"rows"`
		Gap      float64 `json:"gap"`
	}
	const read = `(function(){
  var r = document.getElementById("observe-101"), f = r.querySelector('[data-col="factory"]'), h = r.querySelector('[data-col="human"]');
  return {factory: f.innerText, human: h.innerText, same: f.parentElement === h.parentElement,
    gap: Math.abs(f.getBoundingClientRect().top - h.getBoundingClientRect().top),
    overflow: document.documentElement.scrollWidth > window.innerWidth,
    rows: document.querySelectorAll("tr[data-ticket]").length};
})()`
	for _, w := range []int64{1280, 400} {
		tab, closeTab := chromedp.NewContext(ctx)
		if err := chromedp.Do(tab, chromedp.EmulateViewport(w, 900), chromedp.Navigate(base+"/observe"), chromedp.WaitVisible(chromedp.CSS("#observe-101"))); err != nil {
			closeTab()
			t.Fatalf("at %d: %v", w, err)
		}
		got, err := chromedp.Run(tab, chromedp.Evaluate[row](read))
		closeTab()
		if err != nil {
			t.Fatal(err)
		}
		if got.Rows != 2 || !got.Same || got.Gap > 1 || got.Overflow {
			t.Errorf("at %d px: %+v", w, got)
		}
		if !strings.Contains(got.Factory, "factory/101-a1") || !strings.Contains(got.Human, "Closed as done") || !strings.Contains(got.Human, "by dana") {
			t.Errorf("at %d px the row reads %q | %q", w, got.Factory, got.Human)
		}
	}
}
