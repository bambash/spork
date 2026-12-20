// Package hub is the client of the Hugging Face Hub: a search, the detail of
// a repo with its files grouped into the choices of a download, the model
// card, and the download manager.
//
// The client sends a request only when its caller asks: nothing at the start
// and nothing in the background. The download manager is the one exception:
// at the start it goes on with a download that was running or waiting when
// the daemon stopped. Every request goes to the base address of
// Options through package fetch, which allows https only, limits the time
// and the size of every answer, and sends the token only to the host of the
// first address, never after a redirect to another host. The client builds
// every address from the base address and from parts that it validated
// first. It never requests an address that an answer holds.
//
// The token is read at the time of each request that carries it. It never
// appears in a log record, an error or an answer: an answer says only
// whether a token is present.
package hub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

const (
	// DefaultBaseURL is the address of the Hub.
	DefaultBaseURL = "https://huggingface.co"

	// callTimeout is the time limit of one call, with the tries that
	// package fetch makes again after a network error or a 5xx answer.
	callTimeout = 30 * time.Second

	// The size limits of the answers. A search answer holds searchLimit
	// short entries. A repo answer lists every file, which is long for a
	// repo of many quantisations. A model card is text.
	maxSearchBytes = 2 << 20
	maxRepoBytes   = 16 << 20
	maxCardBytes   = 1 << 20

	// searchLimit is the number of results that one search asks for.
	searchLimit = 30

	// defaultRevision is the revision of a repo when the caller names none.
	defaultRevision = "main"
)

// The messages of the errors. They never hold the token, the search text or
// a part of an answer.
const (
	msgRateLimited = "The Hugging Face Hub asks Spork to wait before the next request. Try again later."
	msgOffline     = "Spork could not reach the Hugging Face Hub. Check the network connection, then try again."
	msgTimeout     = "The Hugging Face Hub did not answer within 30 seconds. Try again later."
	msgHubFailed   = "The Hugging Face Hub answered with an error. Try again later."
	msgBadAnswer   = "The Hugging Face Hub sent an answer that Spork cannot read."
	msgTooLarge    = "The answer of the Hugging Face Hub is larger than Spork reads."
	msgNotFound    = "The Hugging Face Hub has no public repo with this ID at this revision. A private repo needs a token with access to it."
	msgGated       = "This repo is gated or private. Accept its terms on the Hugging Face website, and give Spork the token of an account with access."
)

// Options holds what a Client takes from its caller.
type Options struct {
	// Fetch sends the requests. It is required. Its user agent names the
	// product and its version, and nothing about the machine or the user.
	Fetch *fetch.Client
	// BaseURL is the address of the Hub: https, a host, an optional port,
	// and no path. Empty means DefaultBaseURL. Tests give the address of a
	// local server.
	BaseURL string
	// Token returns the token of the Hub, or "" when there is none. The
	// client calls it at each request that may carry the token. Nil means
	// no token. The daemon passes SystemToken.
	Token func() string
	// Logger gets the log records of the client. Nil drops them.
	Logger *slog.Logger
}

// Client is the client of the Hub. It is safe for use by several
// goroutines.
type Client struct {
	fetch *fetch.Client
	base  string
	token func() string
	log   *slog.Logger
}

// New returns a Client. It sends no request.
func New(opts Options) (*Client, error) {
	if opts.Fetch == nil {
		return nil, errors.New("hub: Options.Fetch is required")
	}
	raw := opts.BaseURL
	if raw == "" {
		raw = DefaultBaseURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("hub: the base address must be https with a host and no path")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Client{fetch: opts.Fetch, base: "https://" + u.Host, token: opts.Token, log: logger}, nil
}

// Error is a failure that the API passes to its caller with a stable code.
type Error struct {
	// Code is apitypes.CodeInvalidRequest or one of the CodeHub codes.
	Code string
	// Message is for people. It never holds the token.
	Message string
	// Parameter names the query parameter at fault, for
	// apitypes.CodeInvalidRequest.
	Parameter string
	// RetryAt is when a new request can succeed, for
	// apitypes.CodeHubRateLimited. It is the zero time when the Hub named
	// none.
	RetryAt time.Time

	err error
}

// Error returns the message and the cause. The cause names an address
// without its query string and never a header value.
func (e *Error) Error() string {
	if e.err != nil {
		return e.Message + ": " + e.err.Error()
	}
	return e.Message
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.err }

// invalid returns the error for a query parameter that the client refuses.
func invalid(parameter, message string) *Error {
	return &Error{Code: apitypes.CodeInvalidRequest, Parameter: parameter, Message: message}
}

// badAnswer returns the error for an answer that cannot be decoded.
func badAnswer(what string, err error) *Error {
	return &Error{Code: apitypes.CodeHubBadAnswer, Message: msgBadAnswer, err: fmt.Errorf("decode %s: %w", what, err)}
}

// tokenNow returns the token as it is now, or "" when there is none or when
// it is not a valid token.
func (c *Client) tokenNow() string {
	if c.token == nil {
		return ""
	}
	if token := c.token(); validToken(token) {
		return token
	}
	return ""
}

// read sends one GET request for path under the base address and returns
// the body. The caller builds path from validated parts only. A non-empty
// token goes in the Authorization header; fetch sends it to the base host
// only. The caller reads the token once for each request.
func (c *Client) read(ctx context.Context, path string, maxSize int64, token string) ([]byte, error) {
	req := fetch.BytesRequest{URL: c.base + path, MaxSize: maxSize}
	if token != "" {
		req.Header = http.Header{"Authorization": {"Bearer " + token}}
	}
	return c.fetch.Bytes(ctx, req)
}

// statusCodes maps the status of an answer of the Hub to the code of the
// error that the caller gets.
type statusCodes map[int]string

// messageFor returns the message of a code that statusCodes can give.
func messageFor(code string) string {
	switch code {
	case apitypes.CodeHubGated:
		return msgGated
	case apitypes.CodeHubNotFound:
		return msgNotFound
	}
	return msgBadAnswer
}

// failure turns the error of a request into the error of the call. parent is
// the context of the caller: when it ended, the caller went away, and the
// error is its own and not one of the Hub.
func (c *Client) failure(parent context.Context, what string, err error, codes statusCodes) error {
	if parent.Err() != nil {
		return fmt.Errorf("%s: %w", what, parent.Err())
	}
	c.log.Info("hub: a request failed", "request", what, "error", err)
	var rate *fetch.RateLimitError
	var tooLarge *fetch.TooLargeError
	var status *fetch.HTTPError
	switch {
	case errors.As(err, &rate):
		return &Error{Code: apitypes.CodeHubRateLimited, Message: msgRateLimited, RetryAt: rate.RetryAt, err: err}
	case errors.As(err, &tooLarge):
		return &Error{Code: apitypes.CodeHubAnswerTooLarge, Message: msgTooLarge, err: err}
	case errors.As(err, &status):
		if code, ok := codes[status.StatusCode]; ok {
			return &Error{Code: code, Message: messageFor(code), err: err}
		}
		switch {
		case status.StatusCode == http.StatusTooManyRequests:
			return &Error{Code: apitypes.CodeHubRateLimited, Message: msgRateLimited, err: err}
		case status.StatusCode >= http.StatusInternalServerError:
			return &Error{Code: apitypes.CodeHubOffline, Message: msgHubFailed, err: err}
		}
		return &Error{Code: apitypes.CodeHubBadAnswer, Message: msgBadAnswer, err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Code: apitypes.CodeHubOffline, Message: msgTimeout, err: err}
	default:
		return &Error{Code: apitypes.CodeHubOffline, Message: msgOffline, err: err}
	}
}
