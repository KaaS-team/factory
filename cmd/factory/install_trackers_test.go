package main

import (
	"os"
	"strings"
	"testing"
)

// TestInstallDocNamesTrackerEnv: every tracker's row in the tracker table in docs/install.md names the variables its
// adapter reads, so a user of a new tracker is not left guessing.
func TestInstallDocNamesTrackerEnv(t *testing.T) {
	doc, err := os.ReadFile("../../docs/install.md")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"github":  {envGitHubToken, envGitHubAppKey, envGitHubURL},
		"linear":  {envLinearToken, envLinearURL},
		"jira":    {envJiraToken, envJiraURL},
		"gitlab":  {envGitLabToken, envGitLabURL},
		"azure":   {envAzureToken, envAzureOrgURL},
		"plane":   {envPlaneToken, envPlaneURL},
		"asana":   {envAsanaToken},
		"clickup": {envClickUpToken},
	}
	for name := range trackers {
		vars, ok := want[name]
		if !ok {
			t.Errorf("tracker %q has no expected variables here; add its row to docs/install.md and this test", name)
			continue
		}
		row := ""
		for _, line := range strings.Split(string(doc), "\n") {
			if strings.HasPrefix(line, "| `"+name+"` |") {
				row = line
			}
		}
		if row == "" {
			t.Errorf("docs/install.md has no tracker row for %q", name)
		}
		for _, v := range vars {
			if !strings.Contains(row, "`"+v+"`") {
				t.Errorf("docs/install.md row for %q does not name %s", name, v)
			}
		}
	}
}
