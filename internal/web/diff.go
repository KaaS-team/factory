package web

import (
	"embed"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/redact"
	"github.com/KaaS-team/factory/internal/steer"
)

//go:embed diff.tmpl
var diffFS embed.FS

// Bounds on what the review page draws, so a huge diff cannot exhaust the server or the browser.
const (
	maxDiffBytes = 2 << 20
	maxDiffLines = 20000
)

// commentPrefix starts a line comment's form field name: "c:<line>:<path>".
const commentPrefix = "c:"

// diffLine is one row of a file's diff. Field is the comment field's name on a line of the new
// side (added or context), and empty on a removed line or a hunk header.
type diffLine struct {
	Kind  string // add, del, ctx or hunk
	Old   int
	New   int
	Text  string
	Field string
}

// diffFile is one file of a diff.
type diffFile struct {
	Path     string
	Add, Del int
	Lines    []diffLine
}

// parseDiff reads unified diff text into files. Lines past maxDiffLines are dropped and reported
// as truncated. Every line's text is redacted for secrets.
func parseDiff(text string) (files []diffFile, truncated bool) {
	if len(text) > maxDiffBytes {
		text, truncated = text[:maxDiffBytes], true
	}
	var cur *diffFile
	oldN, newN, rows := 0, 0, 0
	inHunk := false
	for _, l := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			files = append(files, diffFile{Path: gitPath(l)})
			cur, inHunk = &files[len(files)-1], false
			continue
		case !inHunk && strings.HasPrefix(l, "--- "):
			if cur == nil {
				files = append(files, diffFile{})
				cur = &files[len(files)-1]
			}
			if p := strings.TrimPrefix(strings.TrimPrefix(l, "--- "), "a/"); cur.Path == "" && p != "/dev/null" {
				cur.Path = p
			}
			continue
		case !inHunk && strings.HasPrefix(l, "+++ "):
			if p := strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/"); cur != nil && p != "/dev/null" {
				cur.Path = p
			}
			continue
		case strings.HasPrefix(l, "@@ "):
			if cur == nil {
				continue
			}
			o, n, ok := hunkStart(l)
			if !ok {
				continue
			}
			oldN, newN, inHunk = o, n, true
		case !inHunk || cur == nil || l == "" || l[0] == '\\':
			continue
		}
		if rows >= maxDiffLines {
			return files, true
		}
		rows++
		var row diffLine
		switch l[0] {
		case '@':
			row.Kind, row.Text = "hunk", redact.Secrets(l)
		case '+':
			row.Kind, row.New, row.Text = "add", newN, redact.Secrets(l[1:])
			row.Field = commentPrefix + strconv.Itoa(newN) + ":" + cur.Path
			cur.Add++
			newN++
		case '-':
			row.Kind, row.Old, row.Text = "del", oldN, redact.Secrets(l[1:])
			cur.Del++
			oldN++
		case ' ':
			row.Kind, row.Old, row.New, row.Text = "ctx", oldN, newN, redact.Secrets(l[1:])
			row.Field = commentPrefix + strconv.Itoa(newN) + ":" + cur.Path
			oldN++
			newN++
		default:
			inHunk = false // a line no hunk can hold ends it, like the next file's header
			rows--
			continue
		}
		cur.Lines = append(cur.Lines, row)
	}
	return files, truncated
}

// gitPath is the new path from a "diff --git a/x b/y" header, or "" when it cannot tell.
func gitPath(l string) string {
	rest := strings.TrimPrefix(l, "diff --git ")
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return rest[i+3:]
	}
	return ""
}

// hunkStart reads the old and new start lines of "@@ -a[,b] +c[,d] @@".
func hunkStart(l string) (int, int, bool) {
	f := strings.Fields(l)
	if len(f) < 3 || !strings.HasPrefix(f[1], "-") || !strings.HasPrefix(f[2], "+") {
		return 0, 0, false
	}
	num := func(s string) (int, bool) {
		s, _, _ = strings.Cut(s[1:], ",")
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 0
	}
	o, ok1 := num(f[1])
	n, ok2 := num(f[2])
	return o, n, ok1 && ok2
}

type diffView struct {
	Slot        api.Slot
	Files       []diffFile
	Truncated   bool
	Served      bool   // the factory serves diffs at all
	Err         string // the diff could not be loaded
	Done        string
	CanComment  bool // may request changes: steer
	CanApprove  bool
	Finished    bool
	ActionsNote string
}

// diff draws the review page for one run's diff.
func (s *server) diff(w http.ResponseWriter, r *http.Request) {
	sl, ok, ready := s.lookup(w, r)
	if !ok {
		return
	}
	p := principal(r)
	repo := sl.Ticket.Repo
	finished := sl.Phase == api.PhaseMerged || sl.Phase == api.PhaseCanceled
	v := diffView{Slot: sl, Finished: finished, Done: reviewNote(r.URL.Query().Get("done"))}
	if !finished && !ready {
		v.CanComment = s.can(r.Context(), p, contract.ActionRunSteer, repo)
		v.CanApprove = v.CanComment && s.can(r.Context(), p, contract.ActionApprove, repo)
	}
	if !v.CanComment && !finished && !ready {
		v.ActionsNote = "Your role can read this diff but not review it."
		if s.opts.Identity == nil && s.opts.Authorizer == nil {
			v.ActionsNote = "This dashboard is read-only. Start it with --allow-actions to review runs."
		}
	}
	if d, isDiffer := s.ctl.(steer.Differ); isDiffer {
		v.Served = true
		text, err := d.Diff(r.Context(), sl.Ticket.ID)
		if err != nil {
			v.Err = "The diff could not be loaded. Reload to try again."
		} else {
			v.Files, v.Truncated = parseDiff(text)
		}
	}
	if !s.opts.Operator && v.Slot.Session != nil {
		sess := *v.Slot.Session
		sess.Dispatcher, sess.URL = "", ""
		v.Slot.Session = &sess
	}
	s.render(w, r, http.StatusOK, "diff", page{Title: "Review " + string(sl.Ticket.ID), Nav: "board", Data: v})
}

// reviewNote is the confirmation shown after a review.
func reviewNote(done string) string {
	switch done {
	case "changes":
		return "Your comments were sent to the agent."
	case "approved":
		return "Approved. The agent was told."
	case "approved-recorded":
		return "Approved and recorded. The agent was told."
	}
	return ""
}

// review takes a submitted review: it reads the verdict, summary and line comments, checks each
// comment names a line of the current diff, and sends the review to the agent.
func (s *server) review(w http.ResponseWriter, r *http.Request) {
	sl, ok, ready := s.lookup(w, r)
	if !ok {
		return
	}
	verdict := steer.Verdict(r.PostFormValue("verdict"))
	need := contract.ActionRunSteer
	if verdict == steer.Approve {
		need = contract.ActionApprove
	}
	p := principal(r)
	if !s.can(r.Context(), p, need, sl.Ticket.Repo) || !s.can(r.Context(), p, contract.ActionRunSteer, sl.Ticket.Repo) {
		s.fail(w, r, http.StatusForbidden, "Not allowed", "Your role cannot do this. Ask an admin.")
		return
	}
	if ready || sl.Phase == api.PhaseMerged || sl.Phase == api.PhaseCanceled {
		s.fail(w, r, http.StatusConflict, "Nothing to review", "This run is not running, so there is no agent to tell.")
		return
	}
	comments, msg := s.formComments(r, sl.Ticket.ID)
	if msg != "" {
		s.fail(w, r, http.StatusBadRequest, "The review was not sent", msg)
		return
	}
	rv := steer.Review{Verdict: verdict, Summary: strings.TrimSpace(r.PostFormValue("summary")), Comments: comments}
	if err := steer.Validate(rv); err != nil {
		msg := "Choose approve or request changes."
		switch {
		case errors.Is(err, steer.ErrEmpty):
			msg = "Comment on a line or write a summary, then send it."
		case errors.Is(err, steer.ErrTooLarge):
			msg = "The review is too long. Shorten it and send it again."
		}
		s.fail(w, r, http.StatusBadRequest, "The review was not sent", msg)
		return
	}
	recorded, err := steer.Send(r.Context(), s.ctl, sl.Ticket.ID, rv)
	if err != nil {
		s.fail(w, r, http.StatusBadGateway, "Not done", "The factory did not accept it. Try again.")
		return
	}
	done := "changes"
	if verdict == steer.Approve {
		done = "approved"
		if recorded {
			done = "approved-recorded"
		}
	}
	http.Redirect(w, r, "/runs/"+string(sl.Ticket.ID)+"/diff?done="+done, http.StatusSeeOther)
}

// formComments reads the non-empty comment fields. Each must name a line of the new side of the
// run's current diff, so a comment always points at code the agent can find.
// The string is a message for the person when the form is refused.
func (s *server) formComments(r *http.Request, id api.TicketID) ([]steer.Comment, string) {
	if err := r.ParseForm(); err != nil {
		return nil, "The form could not be read. Reload the page and try again."
	}
	var out []steer.Comment
	for k, vals := range r.PostForm {
		rest, isComment := strings.CutPrefix(k, commentPrefix)
		if !isComment {
			continue
		}
		body := strings.TrimSpace(strings.Join(vals, "\n"))
		if body == "" {
			continue
		}
		ln, path, _ := strings.Cut(rest, ":")
		n, err := strconv.Atoi(ln)
		if err != nil || n < 1 || path == "" {
			return nil, "A comment points at no line. Reload the page and try again."
		}
		out = append(out, steer.Comment{File: path, Line: n, Body: body})
		if len(out) > steer.MaxComments {
			return nil, "The review has too many comments. Send fewer at a time."
		}
	}
	if len(out) == 0 {
		return nil, ""
	}
	d, ok := s.ctl.(steer.Differ)
	if !ok {
		return nil, "This factory serves no diff, so line comments cannot be checked."
	}
	text, err := d.Diff(r.Context(), id)
	if err != nil {
		return nil, "The diff could not be loaded to check the comments. Try again."
	}
	lines := map[string]bool{}
	files, _ := parseDiff(text)
	for _, f := range files {
		for _, l := range f.Lines {
			if l.Field != "" {
				lines[l.Field] = true
			}
		}
	}
	for _, c := range out {
		if !lines[commentPrefix+strconv.Itoa(c.Line)+":"+c.File] {
			return nil, "The diff changed since the page loaded. Reload it and comment again."
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out, ""
}
