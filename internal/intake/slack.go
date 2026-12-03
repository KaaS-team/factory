// Package intake receives answers that arrive from outside the factory, such as a Slack button click.
package intake

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KaaS-team/factory/internal/notify"
)

// Slack serves Slack's interactivity request URL. It checks Slack's request signature, reads the
// Approve or Reject button a notify.Slack message carried, and hands the answer to the Resolver,
// the same one every other approval channel uses.
type Slack struct {
	signingSecret []byte
	tokenKey      []byte
	resolver      notify.Resolver
	now           func() time.Time
}

// MaxSkew is how old a Slack request timestamp may be; an older one is a replay.
const MaxSkew = 5 * time.Minute

// NewSlack refuses an empty signing secret or token key, so an unset config cannot accept clicks.
func NewSlack(signingSecret, tokenKey []byte, r notify.Resolver, now func() time.Time) (*Slack, error) {
	if len(signingSecret) == 0 || len(tokenKey) == 0 {
		return nil, errors.New("slack intake needs a signing secret and a token key")
	}
	if now == nil {
		now = time.Now
	}
	return &Slack{signingSecret: signingSecret, tokenKey: tokenKey, resolver: r, now: now}, nil
}

type slackPayload struct {
	Type string `json:"type"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Actions []struct {
		ActionID string `json:"action_id"`
		Value    string `json:"value"`
	} `json:"actions"`
}

// ServeHTTP answers one interactivity request.
func (s *Slack) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil || !s.signed(r.Header, raw) {
		reply(w, http.StatusUnauthorized, "unauthorized", "request signature is not valid")
		return
	}
	form, err := url.ParseQuery(string(raw))
	var p slackPayload
	if err != nil || json.Unmarshal([]byte(form.Get("payload")), &p) != nil || p.Type != "block_actions" || len(p.Actions) != 1 {
		reply(w, http.StatusBadRequest, "bad_request", "expected one block action")
		return
	}
	act := p.Actions[0]
	var d notify.Decision
	switch act.ActionID {
	case notify.ActionApprove:
		d = notify.Approve
	case notify.ActionReject:
		d = notify.Reject
	default:
		reply(w, http.StatusBadRequest, "bad_request", "unknown action")
		return
	}
	a, err := notify.ParseToken(s.tokenKey, act.Value)
	if err != nil {
		reply(w, http.StatusBadRequest, "bad_token", err.Error())
		return
	}
	switch err := s.resolver.Resolve(r.Context(), a, d, "slack:"+p.User.ID); {
	case errors.Is(err, notify.ErrNotAllowed):
		reply(w, http.StatusForbidden, "not_allowed", "you may not answer this approval")
	case errors.Is(err, notify.ErrStale):
		reply(w, http.StatusConflict, "stale", "the PR changed after this approval was requested; approve the new request")
	case err != nil:
		reply(w, http.StatusBadGateway, "resolve_failed", "the approval could not be applied")
	case d == notify.Approve:
		reply(w, http.StatusOK, "", "approved "+a.Repo+"#"+strconv.Itoa(a.PR)+" at "+short(a.SHA))
	default:
		reply(w, http.StatusOK, "", "rejected "+a.Repo+"#"+strconv.Itoa(a.PR))
	}
}

// signed checks Slack's v0 signature: HMAC-SHA256 of "v0:<timestamp>:<body>", within MaxSkew.
func (s *Slack) signed(h http.Header, raw []byte) bool {
	ts := h.Get("X-Slack-Request-Timestamp")
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	if age := s.now().Sub(time.Unix(sec, 0)); age > MaxSkew || age < -MaxSkew {
		return false
	}
	mac := hmac.New(sha256.New, s.signingSecret)
	mac.Write([]byte("v0:" + ts + ":"))
	mac.Write(raw)
	return hmac.Equal([]byte(h.Get("X-Slack-Signature")), []byte("v0="+hex.EncodeToString(mac.Sum(nil))))
}

func short(sha string) string { return sha[:min(len(sha), 12)] }

// reply writes Slack's ephemeral text, plus the error code when there is one.
func reply(w http.ResponseWriter, status int, code, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"response_type": "ephemeral", "text": text}
	if code != "" {
		body["code"] = code
	}
	_ = json.NewEncoder(w).Encode(body)
}
