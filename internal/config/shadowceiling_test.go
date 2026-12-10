package config

import "testing"

// TestShadowModeCeiling: a lower layer may lower the org's mode for a workflow, never raise it, and the
// legacy `shadow: true` does not raise an off workflow to observe.
func TestShadowModeCeiling(t *testing.T) {
	sp, ok := lookup("shadow_modes.deploy")
	if !ok {
		t.Fatal("no spec")
	}
	for _, c := range []struct {
		org, lower string
		breach     bool
	}{{ShadowOff, ShadowOn, true}, {ShadowOff, ShadowObserve, true}, {ShadowObserve, ShadowOn, true}, {ShadowObserve, ShadowOff, false}, {ShadowOn, ShadowObserve, false}} {
		if got := breach(sp, c.org, c.lower) != ""; got != c.breach {
			t.Errorf("org %s, lower %s: breach = %v", c.org, c.lower, got)
		}
	}
	cfg := Config{Shadow: true, ShadowModes: map[string]string{"deploy": ShadowOff}}
	if m := cfg.ShadowMode("deploy"); m != ShadowOff {
		t.Errorf("shadow: true over off = %s", m)
	}
}
