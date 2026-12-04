package report

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Brief is the daily brief: what landed, what was reverted, what was dispatched but not merged and what needed a
// person in the window. It carries ticket ids and PR numbers only, never tokens or cost.
type Brief struct {
	Window    Window
	Merged    []TicketRecord
	Reverted  []TicketRecord
	NotMerged []TicketRecord
	Touched   []TicketRecord
}

// BuildBrief sorts the window's tickets into the brief. A ticket merged in the window is Merged; one
// reverted in the window is Reverted; one dispatched but never merged is NotMerged; one with a chatops
// command or a manual push is Touched as well.
func BuildBrief(recs []TicketRecord, w Window) Brief {
	b := Brief{Window: w}
	in := func(t time.Time) bool { return !t.IsZero() && !t.Before(w.Since) && t.Before(w.Until) }
	for _, r := range recs {
		switch {
		case in(r.MergedAt):
			b.Merged = append(b.Merged, r)
		case r.MergedAt.IsZero() && !r.FirstDispatch.IsZero():
			b.NotMerged = append(b.NotMerged, r)
		}
		if in(r.RevertedAt) {
			b.Reverted = append(b.Reverted, r)
		}
		if r.ChatopsCommands > 0 || r.ManualPushes > 0 {
			b.Touched = append(b.Touched, r)
		}
	}
	return b
}

// WriteBrief renders the brief as markdown.
func WriteBrief(w io.Writer, b Brief) error {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Daily brief\n\n%s to %s\n\n", b.Window.Since.UTC().Format("2006-01-02 15:04Z"), b.Window.Until.UTC().Format("2006-01-02 15:04Z"))
	line := func(label string, rs []TicketRecord, item func(TicketRecord) string) {
		fmt.Fprintf(&sb, "- %s: %d", label, len(rs))
		if len(rs) > 0 {
			items := make([]string, len(rs))
			for i, r := range rs {
				items[i] = item(r)
			}
			slices.Sort(items)
			sb.WriteString(" (" + strings.Join(items, ", ") + ")")
		}
		sb.WriteString("\n")
	}
	withPR := func(r TicketRecord) string {
		if r.PR > 0 {
			return fmt.Sprintf("%s in #%d", r.ID, r.PR)
		}
		return string(r.ID)
	}
	line("Merged", b.Merged, withPR)
	line("Reverted", b.Reverted, withPR)
	line("Not merged", b.NotMerged, func(r TicketRecord) string { return string(r.ID) })
	line("Needed a person", b.Touched, func(r TicketRecord) string {
		return fmt.Sprintf("%s: %d commands, %d pushes", r.ID, r.ChatopsCommands, r.ManualPushes)
	})
	_, err := io.WriteString(w, sb.String())
	return err
}
