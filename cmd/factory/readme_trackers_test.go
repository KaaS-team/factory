package main

import (
	"os"
	"strings"
	"testing"
)

// TestReadmeNamesTrackerEnv: every tracker's row in the README tracker table names the variables its
// adapter reads, so a user of a new tracker is not left guessing.
func TestReadmeNamesTrackerEnv(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"github": {envGitHubToken, envGitHubAppKey, envGitHubURL},
		"linear": {envLinearToken, envLinearURL},
		"jira":   {envJiraToken, envJiraURL},
		"gitlab": {envGitLabToken, envGitLabURL},
		"azure":  {envAzureToken, envAzureOrgURL},
	}
	for name := range trackers {
		vars, ok := want[name]
		if !ok {
			t.Errorf("tracker %q has no expected variables here; add its row to README.md and this test", name)
			continue
		}
		row := ""
		for _, line := range strings.Split(string(readme), "\n") {
			if strings.HasPrefix(line, "| `"+name+"` |") {
				row = line
			}
		}
		if row == "" {
			t.Errorf("README.md has no tracker row for %q", name)
		}
		for _, v := range vars {
			if !strings.Contains(row, "`"+v+"`") {
				t.Errorf("README.md row for %q does not name %s", name, v)
			}
		}
	}
}
