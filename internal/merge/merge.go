// Package merge decides whether a queued change may land: the merge mode, the autopilot mode and the
// hard limits on its size and paths. It holds no I/O; the queue asks it and acts on the answer.
package merge

import (
	"fmt"
	"path"
	"strings"
)

// Mode says how far the factory may go on its own once a change is green.
type Mode string

const (
	// ModeOff never tests or lands anything; the queue only reports.
	ModeOff Mode = "off"
	// ModeTrial tests changes exactly as a merge would and reports what would land, but lands nothing.
	ModeTrial Mode = "trial"
	// ModeConfident lands a change only when its confidence reaches the threshold.
	ModeConfident Mode = "confident"
)

// Autopilot says what a change must wait for before it may land.
type Autopilot string

const (
	// AutopilotDev lands without waiting for CI.
	AutopilotDev Autopilot = "dev"
	// AutopilotStage lands only on a green CI run.
	AutopilotStage Autopilot = "stage"
	// AutopilotProd lands only on a green CI run and a human approval.
	AutopilotProd Autopilot = "prod"
)

// ParseMode reads a mode from config; an empty value is Off, so a missing setting lands nothing.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(strings.ToLower(strings.TrimSpace(s))); m {
	case "":
		return ModeOff, nil
	case ModeOff, ModeTrial, ModeConfident:
		return m, nil
	}
	return "", fmt.Errorf("merge mode %q: want off, trial or confident", s)
}

// ParseAutopilot reads an autopilot mode; an empty value is prod, the strictest.
func ParseAutopilot(s string) (Autopilot, error) {
	switch a := Autopilot(strings.ToLower(strings.TrimSpace(s))); a {
	case "":
		return AutopilotProd, nil
	case AutopilotDev, AutopilotStage, AutopilotProd:
		return a, nil
	}
	return "", fmt.Errorf("autopilot %q: want dev, stage or prod", s)
}

// Limits are hard caps a change must stay under to land without a human. Zero means no cap.
type Limits struct {
	MaxFiles int
	MaxLines int
	// Denied paths are globs (path.Match, or a trailing /** for a whole tree) no change may touch.
	Denied []string
}

// Policy is the whole landing policy for one repository.
type Policy struct {
	Mode      Mode
	Autopilot Autopilot
	// Threshold is the confidence, 0 to 1, that ModeConfident needs to land.
	Threshold float64
	Limits    Limits
}

// CI is the state of a change's CI run.
type CI string

const (
	CIPending CI = "pending"
	CIGreen   CI = "green"
	CIRed     CI = "red"
)

// Change is what the policy needs to know about one queued change.
type Change struct {
	ID         string
	Files      []string
	Lines      int
	Confidence float64
	CI         CI
	Approved   bool
}

// Action is what the queue does with a change.
type Action string

const (
	// Hold leaves the change in the queue untested.
	Hold Action = "hold"
	// Wait keeps the change queued until CI or a human answers.
	Wait Action = "wait"
	// Reject removes the change from the queue for a human to look at.
	Reject Action = "reject"
	// Trial tests the change and reports it would land.
	Trial Action = "trial"
	// Land tests and lands the change.
	Land Action = "land"
)

// Decision is the policy's answer and every reason behind it.
type Decision struct {
	Action  Action
	Reasons []string
}

// Decide applies the limits, then the autopilot, then the merge mode. A limit breach rejects in every
// mode, so Trial reports the same rejections a real merge would hit.
func (p Policy) Decide(c Change) Decision {
	if p.Mode == ModeOff || p.Mode == "" {
		return Decision{Action: Hold, Reasons: []string{"merge mode is off"}}
	}
	if v := p.Limits.Check(c); len(v) > 0 {
		return Decision{Action: Reject, Reasons: v}
	}
	if c.CI == CIRed {
		return Decision{Action: Reject, Reasons: []string{"CI is red"}}
	}
	switch p.Autopilot {
	case AutopilotDev:
	case AutopilotStage:
		if c.CI != CIGreen {
			return Decision{Action: Wait, Reasons: []string{"stage waits for green CI"}}
		}
	default:
		var why []string
		if c.CI != CIGreen {
			why = append(why, "prod waits for green CI")
		}
		if !c.Approved {
			why = append(why, "prod waits for a human approval")
		}
		if len(why) > 0 {
			return Decision{Action: Wait, Reasons: why}
		}
	}
	if p.Mode == ModeTrial {
		return Decision{Action: Trial, Reasons: []string{"trial mode lands nothing"}}
	}
	if c.Confidence < p.Threshold {
		return Decision{Action: Hold, Reasons: []string{fmt.Sprintf("confidence %.2f is under %.2f", c.Confidence, p.Threshold)}}
	}
	return Decision{Action: Land}
}

// Check returns one line per broken limit, or nothing.
func (l Limits) Check(c Change) []string {
	var v []string
	if l.MaxFiles > 0 && len(c.Files) > l.MaxFiles {
		v = append(v, fmt.Sprintf("%d files is over the limit of %d", len(c.Files), l.MaxFiles))
	}
	if l.MaxLines > 0 && c.Lines > l.MaxLines {
		v = append(v, fmt.Sprintf("%d changed lines is over the limit of %d", c.Lines, l.MaxLines))
	}
	for _, f := range c.Files {
		for _, g := range l.Denied {
			if Matches(g, f) {
				v = append(v, fmt.Sprintf("%s is under the denied path %s", f, g))
				break
			}
		}
	}
	return v
}

// Matches reports whether file is covered by glob. A trailing /** covers the whole tree below it.
func Matches(glob, file string) bool {
	file = strings.TrimPrefix(path.Clean("/"+file), "/")
	if dir, ok := strings.CutSuffix(glob, "/**"); ok {
		dir = strings.TrimPrefix(path.Clean("/"+dir), "/")
		return file == dir || strings.HasPrefix(file, dir+"/")
	}
	ok, err := path.Match(glob, file)
	return err == nil && ok
}
