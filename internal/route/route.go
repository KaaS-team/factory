// Package route picks the model a session runs on. Config may name a model per workflow stage,
// tier, ticket kind or size; with none, size routing sends a small ticket to a cheaper model and a
// large one to the strongest. A size label on the ticket wins over the estimate.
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

// Config is the routing config: the `models.<name>` map and the route_by_size switch.
type Config struct {
	Models map[string]string // models.<tier>, models.<size>, models.stage_<node>, models.kind_<label>
	BySize bool              // fall back to the ticket's size when nothing else named a model
}

// The prefixes of the models keys that route a workflow stage (node) or a ticket kind (label).
const (
	StagePrefix = "stage_"
	KindPrefix  = "kind_"
)

// Resolve is the one place a brief's model is chosen. The first step that names a model wins:
//  1. models.stage_<node> for the brief's workflow node;
//  2. the model already on the brief (a workflow tier), mapped through models.<tier> when config names it;
//  3. models.kind_<label> for the ticket's first label that has one (labels compare lower-cased);
//  4. with BySize, models.<size> for the ticket's size, else the agent's built-in Defaults table.
//
// Nothing named leaves the model empty, so the agent keeps its own default.
func (c Config) Resolve(b api.Brief, t api.Ticket) api.Brief {
	if m := c.Models[StagePrefix+b.Node]; b.Node != "" && m != "" {
		b.Model = m
		return b
	}
	if b.Model != "" {
		if m := c.Models[b.Model]; m != "" {
			b.Model = m
		}
		return b
	}
	for _, l := range t.Labels {
		if m := c.Models[KindPrefix+strings.ToLower(strings.TrimSpace(l))]; m != "" {
			b.Model = m
			return b
		}
	}
	if !c.BySize {
		return b
	}
	size := Classify(t)
	if m := c.Models[string(size)]; m != "" {
		b.Model = m
		return b
	}
	agent := b.Agent
	if agent == "" {
		agent = "claude"
	}
	b.Model = Defaults[agent].Model(size)
	return b
}
