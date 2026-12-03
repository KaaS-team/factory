// Package schedule orders tickets so two that name an overlapping folder never run at once: the older
// one runs first and the newer waits for it.
package schedule

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Ticket is what the scheduler reads from a tracker issue.
type Ticket struct {
	ID      string
	Created time.Time
	Body    string
}

// pathRe finds backticked repo paths: at least one slash, no spaces, no URL scheme.
var pathRe = regexp.MustCompile("`([A-Za-z0-9_.\\-]+(?:/[A-Za-z0-9_.\\-*]*)+)`")

// Folders returns the folders a ticket body names in backticks. A path to a file counts as its folder.
func Folders(body string) []string {
	var out []string
	for _, m := range pathRe.FindAllStringSubmatch(body, -1) {
		p := strings.TrimSuffix(strings.TrimSuffix(m[1], "**"), "*")
		if strings.Contains(p, "://") {
			continue
		}
		if !strings.HasSuffix(p, "/") && path.Ext(p) != "" {
			p = path.Dir(p)
		}
		p = path.Clean(p)
		if p == "." || p == "/" || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Overlap reports whether any folder in a is the same as, or inside, a folder in b, or the reverse.
func Overlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/") {
				return true
			}
		}
	}
	return false
}

// older orders by creation time, then by ID so ties come out the same on every run.
func older(a, b Ticket) int {
	if c := a.Created.Compare(b.Created); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// Blockers maps each ticket to the older tickets it shares a folder with, oldest first.
func Blockers(tickets []Ticket) map[string][]string {
	ts := slices.Clone(tickets)
	slices.SortStableFunc(ts, older)
	folders := make([][]string, len(ts))
	for i, t := range ts {
		folders[i] = Folders(t.Body)
	}
	out := map[string][]string{}
	for i, t := range ts {
		for j := range i {
			if Overlap(folders[i], folders[j]) {
				out[t.ID] = append(out[t.ID], ts[j].ID)
			}
		}
	}
	return out
}

// Ready returns the tickets that may start now, oldest first: not done, not running, and with every
// overlapping older ticket done.
func Ready(tickets []Ticket, done, running map[string]bool) []Ticket {
	blockers := Blockers(tickets)
	var out []Ticket
	for _, t := range tickets {
		if done[t.ID] || running[t.ID] {
			continue
		}
		if slices.ContainsFunc(blockers[t.ID], func(id string) bool { return !done[id] }) {
			continue
		}
		out = append(out, t)
	}
	slices.SortStableFunc(out, older)
	return out
}
