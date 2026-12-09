package apply

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// applyWorkflow is the staged apply workflow, the job that holds the write token.
const applyWorkflow = "../../ci/apply.yml"

type wfStep struct {
	Name string            `yaml:"name"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
}

type wfJob struct {
	Permissions map[string]string `yaml:"permissions"`
	Steps       []wfStep          `yaml:"steps"`
}

// TestStagedWorkflowAppliesTheProposal: ci/apply.yml downloads the agent run's proposal and
// runs `factory apply` on it, with a factory built from the checkout before the proposal can
// change it, and pushes only after apply succeeded. Write access lives on that one job.
func TestStagedWorkflowAppliesTheProposal(t *testing.T) {
	b, err := os.ReadFile(applyWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]wfJob  `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	if len(wf.Permissions) != 0 {
		t.Errorf("workflow-level permissions = %v; grant write only on the apply job", wf.Permissions)
	}
	job, ok := wf.Jobs["apply"]
	if !ok {
		t.Fatalf("%s has no apply job", applyWorkflow)
	}
	if job.Permissions["contents"] != "write" {
		t.Errorf("apply job contents permission = %q, want write", job.Permissions["contents"])
	}

	at := func(pred func(string) bool) int {
		return slices.IndexFunc(job.Steps, func(s wfStep) bool { return pred(s.Run) })
	}
	build := at(func(r string) bool { return strings.Contains(r, `go build -o "$RUNNER_TEMP/factory" ./cmd/factory`) })
	fetch := at(func(r string) bool {
		return strings.Contains(r, "gh run download") && strings.Contains(r, "--name proposal") && strings.Contains(r, `--dir "$RUNNER_TEMP/proposal"`)
	})
	apply := at(func(r string) bool {
		return strings.Contains(r, `"$RUNNER_TEMP/factory" apply "$RUNNER_TEMP/proposal/proposal.json"`)
	})
	push := at(func(r string) bool { return strings.Contains(r, "git push") })
	switch {
	case apply < 0:
		t.Fatal("no step runs factory apply on the downloaded proposal.json")
	case build < 0 || build > apply:
		t.Errorf("factory must be built from the checkout before apply (build step %d, apply step %d)", build, apply)
	case fetch < 0 || fetch > apply:
		t.Errorf("the proposal artifact must be downloaded before apply (download step %d, apply step %d)", fetch, apply)
	case push >= 0 && push < apply:
		t.Errorf("a push runs before apply (push step %d, apply step %d)", push, apply)
	}

	// The run id is caller input: it must reach the shell as an env value, never as text
	// spliced into a script.
	for i, s := range job.Steps {
		if strings.Contains(s.Run, "${{") {
			t.Errorf("step %d (%s) splices an expression into its script; pass it through env", i, s.Name)
		}
	}
	if fetch >= 0 && !strings.Contains(job.Steps[fetch].Run, `*[!0-9]*`) {
		t.Error("the download step must refuse a run_id that is not a number")
	}
}
