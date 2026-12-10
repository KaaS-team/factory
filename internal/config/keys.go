package config

import (
	"strings"
	"time"
)

// Layer names one source of configuration, from lowest precedence to highest.
type Layer string

// The layers, in precedence order. A later layer wins over an earlier one.
const (
	LayerBuiltin Layer = "builtin"
	LayerOrg     Layer = "org"
	LayerTeam    Layer = "team"
	LayerRepo    Layer = "repo"
	LayerEnv     Layer = "env"
	LayerFlags   Layer = "flags"
)

// Layers lists every layer from lowest to highest precedence.
func Layers() []Layer {
	return []Layer{LayerBuiltin, LayerOrg, LayerTeam, LayerRepo, LayerEnv, LayerFlags}
}

type kind int

const (
	kString kind = iota
	kInt
	kFloat
	kDuration
	kList
	kBool
	kRisk
	kRole
	kShadowMode
)

// ceiling is how an org value bounds the layers below it.
type ceiling int

const (
	ceilNone      ceiling = iota
	ceilMax               // a lower layer may lower the number, never raise it
	ceilSubset            // a lower layer may only remove entries from the list
	ceilRisk              // a lower layer may only pick a risk at or below the org's
	ceilFalse             // when the org sets false, a lower layer cannot set true
	ceilTrue              // when the org sets true, a lower layer cannot set false
	ceilForceTrue         // when the org sets true the value is true, whatever a lower layer sets
	ceilFloor             // the value is never below the org's role; a lower layer may only raise it
	ceilMode              // a lower layer may only pick a shadow mode at or below the org's (off, observe, on)
)

// spec describes one config key: its type, its bound, its minimum and its builtin value.
type spec struct {
	key  string
	kind kind
	ceil ceiling
	min  float64
	def  any
}

var risks = []string{"low", "medium", "high"}

// roles lists the repository roles from least to most access.
var roles = []string{"read", "triage", "write", "maintain", "admin"}

// specs is the one table of keys. Keys under "models." are open: any tier name is a string. Keys
// under "shadow_modes." are open too: any workflow name, valued off, observe or on.
var specs = []spec{
	{key: "repo", kind: kString, def: ""},
	{key: "tracker", kind: kString, def: "github"},
	{key: "brand_footer", kind: kString, def: ""},
	{key: "approval", kind: kString, def: "risk"},
	{key: "dispatcher", kind: kString, def: DefaultDispatcher},
	{key: "slots", kind: kInt, ceil: ceilMax, min: 1, def: 6},
	{key: "workflow", kind: kString, def: "feature-to-pr"},
	// agents names coding agents from internal/agent; the first runs local stages (any of them).
	// `factory doctor` fails on a name it does not know or whose binary is not on PATH.
	{key: "agents", kind: kList, ceil: ceilSubset, def: []string{"claude"}},
	{key: "packs", kind: kList, ceil: ceilSubset, def: []string{}},
	{key: "budgets.node", kind: kFloat, ceil: ceilMax, def: 5.0},
	{key: "budgets.ticket", kind: kFloat, ceil: ceilMax, def: 12.0},
	{key: "budgets.team_day", kind: kFloat, ceil: ceilMax, def: 100.0},
	{key: "budgets.month", kind: kFloat, ceil: ceilMax, def: 0.0},
	{key: "merge_mode", kind: kString, def: "queue"},
	{key: "batch_size", kind: kInt, ceil: ceilMax, min: 1, def: 1},
	{key: "stall_after", kind: kDuration, def: 20 * time.Minute},
	{key: "models_allowed", kind: kList, ceil: ceilSubset, def: []string{}},
	{key: "base", kind: kString, def: "main"},
	{key: "poll_interval", kind: kDuration, def: 15 * time.Second},
	{key: "stage_timeout", kind: kDuration, def: 15 * time.Minute},
	{key: "max_retries", kind: kInt, ceil: ceilMax, min: 0, def: 3},
	{key: "max_open_prs", kind: kInt, ceil: ceilMax, min: 1, def: 3},
	{key: "gates", kind: kList, def: []string{}},
	{key: "protected_paths", kind: kList, def: []string{}},
	{key: "risk_max", kind: kRisk, ceil: ceilRisk, def: "high"},
	{key: "auto_merge", kind: kBool, ceil: ceilFalse, def: false},
	{key: "auto_merge_max_risk", kind: kRisk, ceil: ceilRisk, def: "low"},
	{key: "requester_cannot_approve", kind: kBool, ceil: ceilTrue, def: true},
	// shadow is the legacy global switch: true means every workflow observes (ShadowMode).
	{key: "shadow", kind: kBool, ceil: ceilForceTrue, def: false},
	{key: "sandbox", kind: kBool, ceil: ceilTrue, def: true},
	{key: "sandbox_runtime", kind: kString, def: ""},
	// route_by_size picks a brief's model from the ticket's size (internal/route) when nothing else set one.
	{key: "route_by_size", kind: kBool, def: false},
	// spec_approval makes `factory run` start only tickets a person labelled spec-approved, and only while
	// their title and body match the hash recorded at approval (internal/intake).
	{key: "spec_approval", kind: kBool, ceil: ceilTrue, def: false},
	{key: "trust.min_role", kind: kRole, ceil: ceilFloor, def: "write"},
	{key: "trust.allow", kind: kList, def: []string{}},
	{key: "learn.sink_command", kind: kString, def: ""},
	{key: "learn.sink_tool", kind: kString, def: ""},
	{key: "notify.channels", kind: kList, def: []string{}},
	{key: "notify.approvers", kind: kList, def: []string{}},
	{key: "notify.telegram_chat_id", kind: kString, def: ""},
	{key: "notify.telegram_api", kind: kString, def: ""},
	{key: "notify.pagerduty_url", kind: kString, def: ""},
	{key: "notify.email_smtp", kind: kString, def: ""},
	{key: "notify.email_from", kind: kString, def: ""},
	{key: "notify.email_to", kind: kList, def: []string{}},
	{key: "notify.sensitive", kind: kList, def: []string{}},
	{key: "landing.mode", kind: kString, def: "off"},
	{key: "landing.autopilot", kind: kString, def: "prod"},
	{key: "landing.threshold", kind: kFloat, def: 0.9},
	{key: "landing.max_files", kind: kInt, min: 0, def: 0},
	{key: "landing.max_lines", kind: kInt, min: 0, def: 0},
	{key: "landing.denied", kind: kList, def: []string{}},
	{key: "landing.max_batch", kind: kInt, min: 0, def: 8},
	{key: "landing.test_cmd", kind: kString, def: ""},
	{key: "landing.land_cmd", kind: kString, def: ""},
	{key: "landing.revert_watch", kind: kBool, ceil: ceilFalse, def: false},
	{key: "landing.watch_window", kind: kDuration, def: 60 * time.Minute},
	{key: "landing.ci_cmd", kind: kString, def: ""},
	{key: "landing.revert_cmd", kind: kString, def: ""},
	// egress.allow is the host allowlist of `factory egress`; an org value bounds every lower layer.
	{key: "egress.allow", kind: kList, ceil: ceilSubset, def: []string{}},
	{key: "github_app.id", kind: kInt, min: 0, def: 0},
	{key: "github_app.installation_id", kind: kInt, min: 0, def: 0},
	{key: "github_app.key_file", kind: kString, def: ""},
}

// foreign lists the top-level keys of the factory-config org and team files that this package
// accepts and ignores, because they describe the org rather than set a runner value.
var foreign = map[string]bool{
	"name": true, "mission": true, "repos": true, "locked": true, "teams": true,
	"source": true, "roles": true, "approvers": true,
}

// foreignPolicy lists the factory-config "policy" keys with no runner meaning here.
var foreignPolicy = map[string]bool{"deny": true, "preapprove": true, "extend": true}

// policyAlias maps a factory-config "policy" key path to the key it sets here.
var policyAlias = map[string]string{
	"policy.risk_max":                           "risk_max",
	"policy.auto_merge.allowed":                 "auto_merge",
	"policy.auto_merge.max_risk":                "auto_merge_max_risk",
	"policy.models":                             "models_allowed",
	"policy.approvals.requester_cannot_approve": "requester_cannot_approve",
	"policy.budget_usd_month":                   "budgets.month",
	"policy.protected_paths":                    "protected_paths",
}

// lookup finds the spec of a key, including the open "models.<tier>" and "shadow_modes.<workflow>" keys.
func lookup(key string) (spec, bool) {
	for _, s := range specs {
		if s.key == key {
			return s, true
		}
	}
	if tier, ok := strings.CutPrefix(key, "models."); ok && tier != "" && !strings.Contains(tier, ".") {
		return spec{key: key, kind: kString}, true
	}
	if wf, ok := strings.CutPrefix(key, "shadow_modes."); ok && wf != "" && !strings.Contains(wf, ".") {
		return spec{key: key, kind: kShadowMode, ceil: ceilMode}, true
	}
	return spec{}, false
}
