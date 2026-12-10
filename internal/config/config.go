// Package config resolves the runner's settings from layered sources: builtin defaults, the org,
// team and repo files, FACTORY_* environment variables and flags, later layers winning. The org
// layer is a ceiling that the layers below it can lower but never raise. cmd/factory loads it once at startup and hands the result to the commands.
package config

import (
	"reflect"
	"strings"
	"time"
)

// DefaultDispatcher is the dispatcher a config gets when no layer sets one, and the one `factory init`
// writes. It is local because the routines API behind claude-cloud is not yet confirmed against the
// live service (see internal/dispatch/routines).
const DefaultDispatcher = "local"

// DispatcherNote returns the one-line note to print when a config uses dispatcher, or "" when there
// is nothing to say. An existing config that names claude-cloud keeps it; the note says why local is
// now the default.
func DispatcherNote(dispatcher string) string {
	if dispatcher != "claude-cloud" {
		return ""
	}
	return "note: dispatcher claude-cloud uses an API not yet confirmed against the live service; " +
		"new configs default to dispatcher: " + DefaultDispatcher
}

// Budgets caps spend at the node, ticket, team-day and month level. Zero means no cap.
type Budgets struct {
	Node    float64 `key:"node"`
	Ticket  float64 `key:"ticket"`
	TeamDay float64 `key:"team_day"`
	Month   float64 `key:"month"`
}

// Trust says who may run /factory chatops: logins in Allow, and anyone whose role is at least MinRole.
type Trust struct {
	MinRole string   `key:"min_role"`
	Allow   []string `key:"allow"`
}

// Landing is the landing policy and hooks `factory merge` runs one queue round under. Mode off lands
// nothing, and the post-merge revert watch runs only when RevertWatch is true.
type Landing struct {
	Mode        string        `key:"mode"`
	Autopilot   string        `key:"autopilot"`
	Threshold   float64       `key:"threshold"`
	MaxFiles    int           `key:"max_files"`
	MaxLines    int           `key:"max_lines"`
	Denied      []string      `key:"denied"`
	MaxBatch    int           `key:"max_batch"`
	TestCmd     string        `key:"test_cmd"`
	LandCmd     string        `key:"land_cmd"`
	RevertWatch bool          `key:"revert_watch"`
	WatchWindow time.Duration `key:"watch_window"`
	CICmd       string        `key:"ci_cmd"`
	RevertCmd   string        `key:"revert_cmd"`
}

// Egress is the allowlist `factory egress` starts the session egress proxy with. Allow names the
// only hosts a session may reach; an empty list refuses every destination.
type Egress struct {
	Allow []string `key:"allow"`
}

// Learn sends each new lesson to an MCP tool. SinkCommand is the stdio MCP server to start and
// SinkTool the tool to call on it; both empty means no sink.
type Learn struct {
	SinkCommand string `key:"sink_command"`
	SinkTool    string `key:"sink_tool"`
}

// Notify configures alert and approval channels. A channel is off unless it is listed in Channels.
// Secrets (webhook URLs, bot tokens, routing keys, signing keys) are read only from environment
// variables; these keys hold ids, addresses and endpoints that are not secret.
type Notify struct {
	Channels       []string `key:"channels"`
	Approvers      []string `key:"approvers"`
	TelegramChatID string   `key:"telegram_chat_id"`
	TelegramAPI    string   `key:"telegram_api"`
	PagerDutyURL   string   `key:"pagerduty_url"`
	EmailSMTP      string   `key:"email_smtp"`
	EmailFrom      string   `key:"email_from"`
	EmailTo        []string `key:"email_to"`
	Sensitive      []string `key:"sensitive"` // paths whose change alerts; empty is notify.DefaultRules
}

// GitHubApp names a GitHub App installation the factory acts as. ID zero means no app: a token
// from the environment is used. KeyFile is a path to the PEM private key, never the key.
type GitHubApp struct {
	ID             int    `key:"id"`
	InstallationID int    `key:"installation_id"`
	KeyFile        string `key:"key_file"`
}

// Config is the resolved runner configuration. The key tags are the paths used in
// .factory/factory.yaml, in FACTORY_* variable names and in flag names.
type Config struct {
	Repo                   string            `key:"repo"`
	BrandFooter            string            `key:"brand_footer"`
	Tracker                string            `key:"tracker"`
	Approval               string            `key:"approval"`
	Dispatcher             string            `key:"dispatcher"`
	Slots                  int               `key:"slots"`
	Workflow               string            `key:"workflow"`
	Agents                 []string          `key:"agents"`
	Packs                  []string          `key:"packs"`
	Budgets                Budgets           `key:"budgets"`
	MergeMode              string            `key:"merge_mode"`
	BatchSize              int               `key:"batch_size"`
	StallAfter             time.Duration     `key:"stall_after"`
	Models                 map[string]string `key:"models"`
	ModelsAllowed          []string          `key:"models_allowed"`
	Base                   string            `key:"base"`
	PollInterval           time.Duration     `key:"poll_interval"`
	StageTimeout           time.Duration     `key:"stage_timeout"`
	MaxRetries             int               `key:"max_retries"`
	MaxOpenPRs             int               `key:"max_open_prs"`
	Gates                  []string          `key:"gates"`
	ProtectedPaths         []string          `key:"protected_paths"`
	RiskMax                string            `key:"risk_max"`
	AutoMerge              bool              `key:"auto_merge"`
	AutoMergeMaxRisk       string            `key:"auto_merge_max_risk"`
	RequesterCannotApprove bool              `key:"requester_cannot_approve"`
	Shadow                 bool              `key:"shadow"`
	ShadowModes            map[string]string `key:"shadow_modes"`
	Sandbox                bool              `key:"sandbox"`
	SandboxRuntime         string            `key:"sandbox_runtime"`
	RouteBySize            bool              `key:"route_by_size"`
	SpecApproval           bool              `key:"spec_approval"`
	Trust                  Trust             `key:"trust"`
	GitHubApp              GitHubApp         `key:"github_app"`
	Learn                  Learn             `key:"learn"`
	Notify                 Notify            `key:"notify"`
	Landing                Landing           `key:"landing"`
	Egress                 Egress            `key:"egress"`
}

// field finds the struct field a key path names. For "models.<tier>" it returns the map and the tier.
func (c *Config) field(key string) (v reflect.Value, tier string, ok bool) {
	v = reflect.ValueOf(c).Elem()
	parts := strings.Split(key, ".")
	for i, p := range parts {
		f, found := byTag(v, p)
		if !found {
			return reflect.Value{}, "", false
		}
		v = f
		if v.Kind() == reflect.Map {
			if i != len(parts)-2 {
				return reflect.Value{}, "", false
			}
			return v, parts[i+1], true
		}
		if v.Kind() == reflect.Struct {
			continue
		}
		return v, "", i == len(parts)-1
	}
	return reflect.Value{}, "", false
}

func byTag(v reflect.Value, tag string) (reflect.Value, bool) {
	t := v.Type()
	for i := range t.NumField() {
		if t.Field(i).Tag.Get("key") == tag {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// Get returns the typed value of a key path such as "slots" or "budgets.team_day". It reports false
// for an unknown key and for a "models.<tier>" key with no value.
func (c *Config) Get(key string) (any, bool) {
	v, tier, ok := c.field(key)
	if !ok {
		return nil, false
	}
	if v.Kind() == reflect.Map {
		m := v.MapIndex(reflect.ValueOf(tier))
		if !m.IsValid() {
			return nil, false
		}
		return m.Interface(), true
	}
	return v.Interface(), true
}

// put stores a coerced value at a key path.
func (c *Config) put(key string, val any) bool {
	v, tier, ok := c.field(key)
	if !ok {
		return false
	}
	if v.Kind() == reflect.Map {
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		v.SetMapIndex(reflect.ValueOf(tier), reflect.ValueOf(val))
		return true
	}
	v.Set(reflect.ValueOf(val))
	return true
}
