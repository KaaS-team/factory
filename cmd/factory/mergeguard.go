package main

import (
	"context"
	"slices"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/mergeq/wire"
	"github.com/KaaS-team/factory/internal/policygate"
	gogithub "github.com/google/go-github/v79/github"
)

// riskOrder ranks the risk classes, lowest first.
var riskOrder = []contract.RiskClass{contract.RiskLow, contract.RiskMedium, contract.RiskHigh}

// mergePolicy answers the guard's auto-merge question from config: auto_merge must be on and the
// class at or below auto_merge_max_risk, and an enterprise policy, when one is set, must allow it too.
// Every other check is left to policygate.
type mergePolicy struct {
	auto    bool
	maxRisk contract.RiskClass
}

func (p mergePolicy) Evaluate(ctx context.Context, r contract.PolicyRequest) contract.Decision {
	deny := contract.Decision{Reason: contract.ReasonPolicyNotAllowlisted}
	if r.Check != contract.CheckAutoMerge {
		return deny
	}
	class, limit := slices.Index(riskOrder, contract.RiskClass(r.Value)), slices.Index(riskOrder, p.maxRisk)
	if !p.auto || class < 0 || class > limit {
		return deny
	}
	if policygate.Check(ctx, contract.CheckAutoMerge, r.Value) != nil {
		return deny
	}
	return contract.Decision{Allow: true, Reason: contract.ReasonPolicyAllowed}
}

func (mergePolicy) Budgets() []contract.BudgetLimit { return nil }

// mergeGuard builds the landing guard for the GitHub merge queue: facts from the PR, the policy
// from config, and items raised in the attention store at file, the one the inbox reads.
func mergeGuard(c config.Config, client *gogithub.Client, owner, repo, file string) (*mergeq.Guard, error) {
	st, err := attention.Open(file)
	if err != nil {
		return nil, err
	}
	f := wire.Facts{Client: client, Owner: owner, Repo: repo, Protected: c.ProtectedPaths}
	return &mergeq.Guard{
		Facts:     f.Read,
		Policy:    mergePolicy{auto: c.AutoMerge, maxRisk: contract.RiskClass(c.AutoMergeMaxRisk)},
		Attention: st,
	}, nil
}
