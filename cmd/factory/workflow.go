package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/graph"
	"github.com/KaaS-team/factory/internal/graph/checkpoint"
	"github.com/KaaS-team/factory/internal/ledger"
	"github.com/KaaS-team/factory/internal/tutor"
)

// Tier names the tutor policy and a workflow's `tier:` keys use. config `models.<tier>` maps each to a model.
const (
	studentTier = "small"
	teacherTier = "large"
)

// workflowGraph loads the workflow ticket id runs from the repo at root: the default for "", else the
// file .factory/workflows/<name>.yml, .yaml or .md. When the workflow has prompt variants
// (<name>@<variant> files, graph.VariantFiles), ledger.PickVariant picks one for id, so the variants
// run side by side and the ticket keeps its variant across restarts. A file that does not load is an
// error naming it, and so is a node the run loop cannot run: it runs agent nodes only.
func workflowGraph(root, name string, id api.TicketID) (*graph.Graph, error) {
	g, err := loadVariant(root, name, id)
	if err != nil {
		return nil, err
	}
	for _, n := range g.Nodes() {
		if n.Kind != graph.KindAgent {
			return nil, fmt.Errorf("workflow %s: node %s is a %s node; factory run runs agent nodes only", g.Name, n.ID, n.Kind)
		}
	}
	return g, nil
}

// loadVariant loads the variant of the workflow picked for id, named as the workflow with Variant set,
// or the workflow itself when it has no variants.
func loadVariant(root, name string, id api.TicketID) (*graph.Graph, error) {
	wf := filepath.Base(name)
	if name == "" {
		wf = graph.DefaultWorkflow
	}
	files := graph.VariantFiles(root, wf)
	if len(files) == 0 {
		return loadWorkflow(root, name)
	}
	v := ledger.PickVariant(string(id), slices.Sorted(maps.Keys(files)))
	g, err := graph.Load(files[v])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", files[v], err)
	}
	g.Name, g.Variant = wf, v
	return g, nil
}

func loadWorkflow(root, name string) (*graph.Graph, error) {
	if name == "" {
		return graph.LoadDefault(root)
	}
	name = filepath.Base(name)
	p := graph.WorkflowFile(root, name)
	if p == "" {
		return nil, fmt.Errorf("workflow %q: no file .factory/workflows/%s.yml, .yaml or .md", name, name)
	}
	g, err := graph.Load(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return g, nil
}

// checkShadowModes refuses an off or observe entry that names no workflow in root: the mode is matched
// against the loaded workflow's name, so such an entry would leave the workflow it meant running for real.
func checkShadowModes(root string, modes map[string]string) error {
	if len(modes) == 0 {
		return nil
	}
	def, err := graph.LoadDefault(root)
	if err != nil {
		return err
	}
	names := []string{def.Name}
	files, _ := filepath.Glob(filepath.Join(root, ".factory", "workflows", "*"))
	for _, p := range files {
		base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if wf, _, variant := strings.Cut(base, "@"); variant {
			names = append(names, wf)
		} else if g, err := graph.Load(p); err == nil {
			names = append(names, g.Name)
		}
	}
	for _, wf := range slices.Sorted(maps.Keys(modes)) {
		if modes[wf] != config.ShadowOn && !slices.Contains(names, wf) {
			return fmt.Errorf("shadow_modes.%s names no workflow here, so it would hold nothing back; workflows: %s", wf, strings.Join(slices.Compact(slices.Sorted(slices.Values(names))), ", "))
		}
	}
	return nil
}

// stagesFor is how the run loop walks workflows in the working directory. The tutor picks tiers only when
// config names a model for both tiers; a node that pins a tier gets it either way.
func stagesFor(cfg config.Config) (*core.Stages, error) {
	cp, err := openCheckpoints()
	if err != nil {
		return nil, err
	}
	s := &core.Stages{Graph: func(name string, id api.TicketID) (*graph.Graph, error) { return workflowGraph(".", name, id) }, Checkpoints: cp}
	if cfg.Models[studentTier] != "" && cfg.Models[teacherTier] != "" {
		s.Policy = tutor.Policy{Student: studentTier, Teacher: teacherTier, MaxStudentAttempts: 2, TeacherVerifies: true}
	}
	return s, nil
}

// openCheckpoints opens the file that holds each ticket's place in its workflow, so a restart
// resumes at the node it had reached instead of the first one.
func openCheckpoints() (*checkpoint.Store, error) {
	if err := os.MkdirAll(filepath.Dir(checkpointPath), 0o755); err != nil {
		return nil, err
	}
	return checkpoint.Open(checkpointPath)
}
