package github

import (
	"path"
	"strconv"
	"strings"
)

// PlanCriterion is one acceptance line of the plan: its AC-n id and its text.
type PlanCriterion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// planCriteria is the plan's acceptance lines: its criteria, else the older acceptance strings
// numbered AC-1..n in order.
func planCriteria(criteria []PlanCriterion, acceptance []string) []PlanCriterion {
	if len(criteria) > 0 {
		return criteria
	}
	out := make([]PlanCriterion, len(acceptance))
	for i, a := range acceptance {
		out[i] = PlanCriterion{ID: "AC-" + strconv.Itoa(i+1), Text: a}
	}
	return out
}

// ReviewAcceptance checks each plan criterion against the verdict before the PR opens. A criterion
// is ticked only when the verdict passed it; one the verdict left out is unverified, so it lands in
// Not verified rather than reading as done. It returns the "## Acceptance" section (empty without a
// plan) and the criteria for RenderEvidence: the plan's, in order, then any the verdict added.
func ReviewAcceptance(plan []PlanCriterion, verdict []Criterion) (acceptance string, reviewed []Criterion) {
	byID := map[string]Criterion{}
	for _, c := range verdict {
		byID[c.ID] = c
	}
	seen := map[string]bool{}
	lines := []string{"## Acceptance", ""}
	for _, p := range plan {
		c, ok := byID[p.ID]
		if !ok {
			c = Criterion{ID: p.ID, Status: "unverified", Gap: "the verdict did not report it"}
		}
		seen[p.ID] = true
		reviewed = append(reviewed, c)
		box := "- [ ] "
		if c.Status == "pass" {
			box = "- [x] "
		}
		text := strings.TrimSpace(p.Text)
		if p.ID != "" {
			text = p.ID + ": " + text
		}
		lines = append(lines, box+text)
	}
	for _, c := range verdict {
		if !seen[c.ID] {
			reviewed = append(reviewed, c)
		}
	}
	if len(plan) == 0 {
		return "", reviewed
	}
	return strings.Join(lines, "\n"), reviewed
}

// RenderDrift builds the "## Drift" section: the spec (the plan's files to touch) against the diff.
// A plan entry matches a diff file exactly, as a directory when it ends in "/", or as a glob. No
// planned files leaves the section out, since there is nothing to compare against.
func RenderDrift(planned, diff []string) string {
	if len(planned) == 0 {
		return ""
	}
	used := make([]bool, len(planned))
	var extra []string
	for _, f := range diff {
		hit := false
		for i, p := range planned {
			if driftMatch(p, f) {
				used[i], hit = true, true
			}
		}
		if !hit {
			extra = append(extra, "`"+f+"`")
		}
	}
	var missing []string
	for i, p := range planned {
		if !used[i] {
			missing = append(missing, "`"+p+"`")
		}
	}
	lines := []string{"## Drift", ""}
	if len(extra) == 0 && len(missing) == 0 {
		lines = append(lines, "- None: the diff touches the planned files and nothing else.")
	}
	if len(extra) > 0 {
		lines = append(lines, "- In the diff, not in the plan: "+strings.Join(extra, ", "))
	}
	if len(missing) > 0 {
		lines = append(lines, "- In the plan, not in the diff: "+strings.Join(missing, ", "))
	}
	return strings.Join(lines, "\n")
}

func driftMatch(planned, file string) bool {
	planned = strings.TrimPrefix(strings.TrimSpace(planned), "./")
	if planned == file {
		return true
	}
	if strings.HasSuffix(planned, "/") {
		return strings.HasPrefix(file, planned)
	}
	ok, err := path.Match(planned, file)
	return err == nil && ok
}
