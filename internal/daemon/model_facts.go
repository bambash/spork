package daemon

import (
	"slices"

	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/gateway"
)

// gatewayModelOf returns a model of the fleet with its facts, as the model
// list of the gateway takes it. The result shares no memory with a.
func gatewayModelOf(a fleet.Advertised) gateway.Model {
	m := gateway.Model{
		ID:              a.Entry.Ref.ID,
		Recipes:         slices.Clone(a.Recipes),
		Name:            a.Entry.Ref.Name,
		Engine:          string(a.Entry.Engine),
		Format:          string(a.Entry.Ref.Format),
		ContextLength:   a.Facts.ContextLength,
		MaxOutputTokens: a.Facts.MaxOutputTokens,
		Vision:          a.Facts.Vision,
		ReasoningLevels: slices.Clone(a.Facts.ReasoningLevels),
		Alias:           a.Facts.Owner.Alias,
		Draft:           a.Entry.Kind.IsDraft(),
		Unsupported:     a.Unsupported,
	}
	if a.Facts.Reasoning != nil {
		reasons := *a.Facts.Reasoning
		m.Reasoning = &reasons
	}
	for _, f := range a.KnownFailures {
		m.KnownFailures = append(m.KnownFailures, string(f.Code))
	}
	return m
}
