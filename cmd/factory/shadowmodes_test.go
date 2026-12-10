package main

import (
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/config"
)

// TestShadowModesMustNameAWorkflow: the run loop's default workflow is issue-to-pr, so an entry for any
// other name that no file holds is refused rather than ignored.
func TestShadowModesMustNameAWorkflow(t *testing.T) {
	root := t.TempDir()
	if err := checkShadowModes(root, map[string]string{"issue-to-pr": "observe", "elsewhere": "on"}); err != nil {
		t.Fatalf("known and on entries: %v", err)
	}
	err := checkShadowModes(root, map[string]string{"feature-to-pr": "observe"})
	if err == nil || !strings.Contains(err.Error(), "workflows: issue-to-pr") {
		t.Fatalf("unknown observe entry: %v", err)
	}
	t.Chdir(root)
	t.Setenv("GITHUB_TOKEN", "t")
	if _, err := buildDeps(config.Config{Tracker: "github", Repo: "acme/shop", Dispatcher: "local", Slots: 1, Base: "main", ShadowModes: map[string]string{"feature-to-pr": "observe"}}); err == nil || !strings.Contains(err.Error(), "shadow_modes.feature-to-pr") {
		t.Fatalf("buildDeps: %v", err)
	}
}
