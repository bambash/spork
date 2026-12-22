package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Doer sends one HTTP request. An *http.Client is a Doer. An adapter takes
// one in its constructor, so a test controls the transport and nothing uses
// a global client.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// NewClient returns an HTTP client for questions to an engine on loopback.
// It uses no proxy, because no proxy is ever right for loopback. It follows
// no redirect, because a redirect could carry the key of the engine to
// another address. A request that takes longer than timeout fails.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil,
			MaxIdleConns:        8,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ErrNoAnswer is the error of Get when the engine gave no answer: nothing
// listens on the port yet, the connection broke, or the answer took too
// long. An engine listens only some time after its process started, so an
// adapter reads this error as "starting" in Ready. The error of a caller
// whose context ended is not ErrNoAnswer, because it says nothing about the
// engine.
var ErrNoAnswer = errors.New("the engine does not answer")

// Get asks a running engine for a path, with the engine key, and returns the
// status code and the body. The path starts with a slash and may hold a
// query. A body longer than maxBytes is an error, so a broken engine cannot
// fill the memory of the daemon.
//
// Get refuses an endpoint whose host is not 127.0.0.1 or ::1, the two
// addresses that an engine may listen on (IsLoopbackHost): the key of an
// engine is never sent to another machine.
//
// Get refuses an endpoint with a masked key. A masked secret holds no key,
// so the request would carry none, and the refusal of the engine would hide
// the reason.
func Get(ctx context.Context, d Doer, ep Endpoint, path string, maxBytes int64) (status int, body []byte, err error) {
	return ask(ctx, d, ep, http.MethodGet, path, nil, maxBytes)
}

// Post sends a JSON body to a running engine, and returns the status code and
// the body. It keeps every rule of Get.
func Post(ctx context.Context, d Doer, ep Endpoint, path string, send []byte, maxBytes int64) (status int, body []byte, err error) {
	return ask(ctx, d, ep, http.MethodPost, path, send, maxBytes)
}

// ask sends one request to a running engine. It holds the rules of Get and
// Post: the loopback address, the masked key and the body limit.
func ask(ctx context.Context, d Doer, ep Endpoint, method, path string, send []byte, maxBytes int64) (status int, body []byte, err error) {
	target, err := url.Parse(ep.URL(path))
	if err != nil {
		return 0, nil, fmt.Errorf("read the address of the engine: %w", err)
	}
	if !IsLoopbackHost(target.Hostname()) {
		return 0, nil, errors.New("the address of the engine is not 127.0.0.1 or ::1")
	}
	if ep.Key.IsMasked() {
		return 0, nil, errors.New("the key of the engine is masked: a masked secret holds no key")
	}
	var reader io.Reader = http.NoBody
	if method == http.MethodPost {
		reader = bytes.NewReader(send)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return 0, nil, fmt.Errorf("build the request for %s: %w", path, err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if key := ep.Key.Reveal(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := d.Do(req)
	if err != nil {
		return 0, nil, noAnswer(ctx, fmt.Errorf("ask the engine for %s: %w", path, err))
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return 0, nil, noAnswer(ctx, fmt.Errorf("read the answer of the engine to %s: %w", path, err))
	}
	if int64(len(body)) > maxBytes {
		return 0, nil, fmt.Errorf("the answer of the engine to %s is longer than %d bytes", path, maxBytes)
	}
	return resp.StatusCode, body, nil
}

// noAnswer marks a failed exchange as ErrNoAnswer, unless the caller ended
// it.
func noAnswer(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return fmt.Errorf("%w: %w", ErrNoAnswer, err)
}
