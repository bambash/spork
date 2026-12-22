package fake

import (
	"context"

	"github.com/bambash/spork/internal/engine"
)

var _ engine.KeyChecker = (*Adapter)(nil)

// ChecksKey asks the fake engine for its model list, the route that refuses
// a request without the key. See engine.AsksForKey.
func (a *Adapter) ChecksKey(ctx context.Context, ep engine.Endpoint) (bool, error) {
	return engine.AsksForKey(ctx, a.http, ep, pathModels, 1<<20)
}
