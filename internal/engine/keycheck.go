package engine

import (
	"context"
	"errors"
	"net/http"
)

// KeyChecker is an adapter that can check whether the server on an endpoint
// is an engine with the key of that endpoint.
type KeyChecker interface {
	// ChecksKey reports whether the server refuses a request without the key
	// and takes the same request with it. The key is sent only after the
	// refusal. An error means that no answer came, or that it cannot be read.
	ChecksKey(ctx context.Context, ep Endpoint) (bool, error)
}

// AsksForKey is ChecksKey for one route that needs the key. It sends the
// request without the key first. Only a refusal (401 or 403) lets the key
// go out, and only the status 200 of the request with the key is an answer
// that the key is right. The body limit maxBytes applies to both answers.
func AsksForKey(ctx context.Context, d Doer, ep Endpoint, path string, maxBytes int64) (bool, error) {
	if ep.Key.IsMasked() || ep.Key.Reveal() == "" {
		return false, errors.New("the key of the engine is empty or masked, so the key question is not asked")
	}
	bare := ep
	bare.Key = Secret{}
	status, _, err := Get(ctx, d, bare, path, maxBytes)
	if err != nil {
		return false, err
	}
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return false, nil
	}
	status, _, err = Get(ctx, d, ep, path, maxBytes)
	if err != nil {
		return false, err
	}
	return status == http.StatusOK, nil
}
