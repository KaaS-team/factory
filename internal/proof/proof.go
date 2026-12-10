// Package proof decides whether a run has earned a merge: the gate is green and, when QA
// evidence is attached, the QA verdict is a pass.
package proof

import (
	"slices"
	"strings"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/plan"
)

// Verdicts the ledger's qa field may hold.
const (
	QAPass       = "pass"
	QAFail       = "fail"
	QAUnverified = "unverified"
	QASkipped    = "skipped"
)

// Evidence is what a run offers as proof.
type Evidence struct {
	GateKnown bool // the gate ran on this head at all
	GateGreen bool
	QA        *contract.LedgerQA // nil: no QA evidence attached
	Goal      *plan.Goal         // nil: the build had no goal checklist; set: Report must complete it
	Report    string             // the build report text
	Planned   []string           // the plan's files; nil skips the scope rule
	Changed   []string           // the files the build changed
	BiteKnown bool               // the goal's tests ran with the change reverted; false skips the bite rule
	Bitten    []string           // the tests that failed with the change reverted
}

// Result is the verdict on a run's proof. Reason is plain English for a customer and is empty when OK.
type Result struct {
	OK     bool
	Reason string
}

// Check returns OK only when the gate is green, the build report completes the goal, every changed
// file is planned or named, every goal test fails with the change reverted (when that was measured)
// and QA, if attached, passed. Missing proof blocks.
// A QA record with no verdict, or an unverified one, counts as attached but not passed.
func Check(e Evidence) Result {
	switch {
	case !e.GateKnown:
		return Result{Reason: "no gate result for this change"}
	case !e.GateGreen:
		return Result{Reason: "the gate is not green"}
	case e.Goal != nil && len(e.Goal.Verify(e.Report)) > 0:
		return CheckReport(*e.Goal, e.Report)
	case unplanned(e) != "":
		return Result{Reason: unplanned(e)}
	case unbitten(e) != "":
		return Result{Reason: unbitten(e)}
	case e.QA == nil, e.QA.Verdict == QASkipped:
		return Result{OK: true}
	case e.QA.Verdict == QAPass:
		return Result{OK: true}
	case e.QA.Verdict == QAFail:
		return Result{Reason: "QA failed"}
	default:
		return Result{Reason: "QA evidence is attached but not verified"}
	}
}

// unplanned names the first changed file the plan does not list and the report's files-outside-plan
// answer does not name, so a build cannot widen its diff behind a "none".
func unplanned(e Evidence) string {
	if e.Planned == nil {
		return ""
	}
	a, _ := plan.Answer(e.Report, plan.FilesOutsidePlan)
	for _, f := range e.Changed {
		if !plan.Overlaps(e.Planned, []string{f}) && !strings.Contains(a, f) {
			return "the build changed " + f + ", which the plan does not list and the " + plan.FilesOutsidePlan + " answer does not name"
		}
	}
	return ""
}

// unbitten names the first goal row whose named test still passes with the change reverted: that
// test would pass without the build, so it proves nothing.
func unbitten(e Evidence) string {
	if e.Goal == nil || !e.BiteKnown {
		return ""
	}
	tests := e.Goal.Tests(e.Report)
	for _, r := range e.Goal.Rows {
		for _, t := range tests[r.ID] {
			if !slices.Contains(e.Bitten, t) {
				return "goal row " + r.ID + " test " + t + " passes with the change reverted"
			}
		}
	}
	return ""
}

// CheckReport fails a build report that leaves a goal row unchecked or a checkpoint unanswered. The
// manager loop and Check both call it, so the agent hears what verify will say.
func CheckReport(g plan.Goal, report string) Result {
	p := g.Verify(report)
	if len(p) == 0 {
		return Result{OK: true}
	}
	return Result{Reason: "the build report is incomplete: " + strings.Join(p, "; ")}
}
