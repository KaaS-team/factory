package main

import (
	"context"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/attention"
)

// attended is a Control that also keeps the attention list in the store file, so the web inbox
// (urgency order, resolve buttons) and the board's evidence badges have items to show. The file is
// reopened per call, so an item another process raised or resolved is seen.
type attended struct {
	api.Control
	file string
}

var _ attention.Lister = attended{}

// withAttention wraps ctl with the attention store at attentionFile.
func withAttention(ctl api.Control) api.Control { return attended{Control: ctl, file: attentionFile} }

func (a attended) Open(ctx context.Context) ([]attention.Item, error) {
	st, err := attention.Open(a.file)
	if err != nil {
		return nil, err
	}
	return st.Open(ctx)
}

func (a attended) Resolve(id string, act attention.Action, by string) error {
	return fileItems(a.file).Resolve(id, act, by)
}
