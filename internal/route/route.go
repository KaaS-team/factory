// Package route picks the model a ticket runs on from its size: a small ticket goes to a cheaper
// model, a large one to the strongest. A size label on the ticket wins over the estimate.
package route

import (
	"strings"

	"github.com/KaaS-team/factory/internal/api"
)

// Size is a ticket's estimated size.
type Size string

// The sizes.
const (
	Small  Size = "small"
	Medium Size = "medium"
	Large  Size = "large"
)

// The estimate's cut points. A ticket is small when it declares at most SmallFiles files, large
// from LargeFiles. With no declared files the body's word count decides instead.
const (
	SmallFiles = 2
	LargeFiles = 8
	SmallWords = 120
	LargeWords = 600
)

// labelSizes maps the size labels a tracker may carry, lower-cased, to a size.
var labelSizes = map[string]Size{
	"size:small": Small, "size:s": Small, "size/s": Small, "size/small": Small,
	"size:medium": Medium, "size:m": Medium, "size/m": Medium, "size/medium": Medium,
	"size:large": Large, "size:l": Large, "size/l": Large, "size/large": Large,
}

// Classify sizes a ticket: its size label when it has one, else its declared files, else its body.
func Classify(t api.Ticket) Size {
	for _, l := range t.Labels {
		if s, ok := labelSizes[strings.ToLower(strings.TrimSpace(l))]; ok {
			return s
		}
	}
	n, small, large := len(t.Files), SmallFiles, LargeFiles
	if n == 0 {
		n, small, large = len(strings.Fields(t.Body)), SmallWords, LargeWords
	}
	switch {
	case n <= small:
		return Small
	case n >= large:
		return Large
	}
	return Medium
}

// Table is the model per size. An empty entry keeps the agent's own default model.
type Table struct {
	Small, Medium, Large string
}

// Defaults holds a table per agent name. An agent with no entry keeps its default for every size.
var Defaults = map[string]Table{
	"claude": {Small: "sonnet", Large: "opus"},
}

// Model is the table's model for a size.
func (t Table) Model(s Size) string {
	switch s {
	case Small:
		return t.Small
	case Large:
		return t.Large
	}
	return t.Medium
}

// Brief sets b.Model from the ticket's size and the agent's default table. A model already on the
// brief, set by a person or by config, is kept.
func Brief(b api.Brief, t api.Ticket) api.Brief {
	if b.Model == "" {
		agent := b.Agent
		if agent == "" {
			agent = "claude"
		}
		b.Model = Defaults[agent].Model(Classify(t))
	}
	return b
}
