package merge

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]Mode{"": ModeOff, "Off": ModeOff, "trial": ModeTrial, " confident ": ModeConfident} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("ParseMode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseMode("yolo"); err == nil {
		t.Error("ParseMode(yolo) took an unknown mode")
	}
	for in, want := range map[string]Autopilot{"": AutopilotProd, "dev": AutopilotDev, "STAGE": AutopilotStage, "prod": AutopilotProd} {
		if got, err := ParseAutopilot(in); err != nil || got != want {
			t.Errorf("ParseAutopilot(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseAutopilot("qa"); err == nil {
		t.Error("ParseAutopilot(qa) took an unknown mode")
	}
}

// TestDecideTable walks every merge mode against every autopilot mode and the CI and approval states
// each one cares about.
func TestDecideTable(t *testing.T) {
	sure := Change{ID: "a", Files: []string{"x.go"}, Lines: 5, Confidence: 0.9, CI: CIGreen, Approved: true}
	with := func(f func(*Change)) Change { c := sure; f(&c); return c }
	cases := []struct {
		name string
		mode Mode
		auto Autopilot
		c    Change
		want Action
	}{
		{"off holds a perfect change", ModeOff, AutopilotDev, sure, Hold},
		{"empty mode is off", "", AutopilotDev, sure, Hold},
		{"trial never lands", ModeTrial, AutopilotDev, sure, Trial},
		{"confident lands at threshold", ModeConfident, AutopilotDev, with(func(c *Change) { c.Confidence = 0.8 }), Land},
		{"confident holds under threshold", ModeConfident, AutopilotDev, with(func(c *Change) { c.Confidence = 0.79 }), Hold},
		{"dev does not wait for CI", ModeConfident, AutopilotDev, with(func(c *Change) { c.CI = CIPending }), Land},
		{"dev still rejects red CI", ModeConfident, AutopilotDev, with(func(c *Change) { c.CI = CIRed }), Reject},
		{"stage waits for CI", ModeConfident, AutopilotStage, with(func(c *Change) { c.CI = CIPending }), Wait},
		{"stage lands without approval", ModeConfident, AutopilotStage, with(func(c *Change) { c.Approved = false }), Land},
		{"prod waits for approval", ModeConfident, AutopilotProd, with(func(c *Change) { c.Approved = false }), Wait},
		{"prod waits for CI", ModeConfident, AutopilotProd, with(func(c *Change) { c.CI = CIPending }), Wait},
		{"prod lands when green and approved", ModeConfident, AutopilotProd, sure, Land},
		{"empty autopilot is prod", ModeConfident, "", with(func(c *Change) { c.Approved = false }), Wait},
		{"trial waits like a merge would", ModeTrial, AutopilotProd, with(func(c *Change) { c.Approved = false }), Wait},
		{"limits reject in trial too", ModeTrial, AutopilotDev, with(func(c *Change) { c.Lines = 1000 }), Reject},
	}
	for _, tc := range cases {
		p := Policy{Mode: tc.mode, Autopilot: tc.auto, Threshold: 0.8, Limits: Limits{MaxFiles: 3, MaxLines: 100}}
		if got := p.Decide(tc.c); got.Action != tc.want {
			t.Errorf("%s: got %s %v, want %s", tc.name, got.Action, got.Reasons, tc.want)
		}
	}
}

func TestLimits(t *testing.T) {
	l := Limits{MaxFiles: 2, MaxLines: 50, Denied: []string{".github/workflows/**", "*.pem", "ee/contract/**"}}
	if v := l.Check(Change{Files: []string{"a.go", "b.go"}, Lines: 50}); len(v) != 0 {
		t.Fatalf("at the limits: %v", v)
	}
	v := l.Check(Change{Files: []string{"a.go", ".github/workflows/go.yml", "key.pem"}, Lines: 51})
	want := []string{"3 files", "51 changed lines", ".github/workflows/go.yml is under", "key.pem is under"}
	if len(v) != len(want) {
		t.Fatalf("got %v, want %d violations", v, len(want))
	}
	for i, w := range want {
		if !strings.HasPrefix(v[i], w) {
			t.Errorf("violation %d = %q, want prefix %q", i, v[i], w)
		}
	}
	for file, want := range map[string]bool{
		"ee/contract": true, "ee/contract/x.go": true, "./ee/contract/a/b.go": true,
		"ee/contractor/x.go": false, "ee/x.go": false, "dir/key.pem": false,
	} {
		got := false
		for _, g := range l.Denied {
			got = got || Matches(g, file)
		}
		if got != want {
			t.Errorf("denied(%q) = %v, want %v", file, got, want)
		}
	}
}
