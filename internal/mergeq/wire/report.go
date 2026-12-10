package wire

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/manager"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/plan"
	gogithub "github.com/google/go-github/v79/github"
)

var _ manager.ReportSource = Facts{}

// goal reads the goal the build prompt carried, from the ticket's acceptance lines, and the build
// report the session pushed as report.md on its report branch. A ticket with no acceptance lines has
// no goal, so has is false. found is false while the report is not pushed; the report is then empty,
// which leaves every row unchecked.
func (f Facts) goal(ctx context.Context, ticket string) (g plan.Goal, report string, has, found bool, err error) {
	n, err := strconv.Atoi(ticket)
	if err != nil {
		return plan.Goal{}, "", false, false, fmt.Errorf("wire: ticket %q is not an issue number", ticket)
	}
	is, _, err := f.Client.Issues.Get(ctx, f.Owner, f.Repo, n)
	if err != nil {
		return plan.Goal{}, "", false, false, fmt.Errorf("wire: read issue %d: %w", n, err)
	}
	if g = plan.ParseGoal(is.GetBody()); len(g.Rows) == 0 {
		return g, "", false, false, nil
	}
	ref := observe.ReportBranch(api.TicketID(ticket))
	fc, _, resp, err := f.Client.Repositories.GetContents(ctx, f.Owner, f.Repo, observe.ReportFile, &gogithub.RepositoryContentGetOptions{Ref: ref})
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return g, "", true, false, nil
	}
	if err != nil {
		return plan.Goal{}, "", false, false, fmt.Errorf("wire: read %s on %s: %w", observe.ReportFile, ref, err)
	}
	if fc == nil {
		return plan.Goal{}, "", false, false, errors.New("wire: " + observe.ReportFile + " on " + ref + " is not a file")
	}
	if report, err = fc.GetContent(); err != nil {
		return plan.Goal{}, "", false, false, fmt.Errorf("wire: decode %s on %s: %w", observe.ReportFile, ref, err)
	}
	return g, report, true, true, nil
}

// Report is the manager's ReportSource: the goal and build report of the ticket whose work branch
// is the pull request's head. ok is false for a PR that is not a factory work branch, a ticket with
// no goal, or a report not pushed yet.
func (f Facts) Report(ctx context.Context, pr int) (plan.Goal, string, bool, error) {
	p, _, err := f.Client.PullRequests.Get(ctx, f.Owner, f.Repo, pr)
	if err != nil {
		return plan.Goal{}, "", false, fmt.Errorf("wire: read pull request %d: %w", pr, err)
	}
	id, ok := observe.TicketOfWorkBranch(p.GetHead().GetRef())
	if !ok {
		return plan.Goal{}, "", false, nil
	}
	g, rep, has, found, err := f.goal(ctx, string(id))
	return g, rep, has && found, err
}
