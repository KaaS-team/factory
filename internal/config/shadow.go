package config

// The per-workflow shadow modes. Off runs nothing for the workflow, observe records what the
// factory would do and makes no branch or pull request, on runs it for real.
const (
	ShadowOff     = "off"
	ShadowObserve = "observe"
	ShadowOn      = "on"
)

// ShadowModes lists the values a shadow_modes.<workflow> key takes.
func ShadowModes() []string { return []string{ShadowOff, ShadowObserve, ShadowOn} }

// ShadowMode is the one resolver of a workflow's shadow mode. An empty workflow is the configured
// default workflow. The legacy global `shadow: true` migrates to observe for every workflow, and wins
// over a shadow_modes entry, so an org that forces shadow on still holds every workflow to observe.
// A workflow with no entry is on.
func (c Config) ShadowMode(workflow string) string {
	if c.Shadow {
		return ShadowObserve
	}
	if workflow == "" {
		workflow = c.Workflow
	}
	if m, ok := c.ShadowModes[workflow]; ok {
		return m
	}
	return ShadowOn
}
