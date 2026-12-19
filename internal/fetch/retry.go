package fetch

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// maxRetries is how often in a row a request is tried again after a
	// failure. For a download, a failure after it got further than before
	// starts the count again.
	maxRetries = 5

	// The wait before try n is backoffBase doubled n-1 times, at most
	// backoffMax, and then between half of that and all of it.
	backoffBase = 500 * time.Millisecond
	backoffMax  = 30 * time.Second

	// maxRetryAfter is the longest wait that a server can ask for and that a
	// download sleeps through. A longer wait ends the call with a
	// RateLimitError, so that the caller can show the time.
	maxRetryAfter = 2 * time.Minute
)

// transientError marks a failure that a second try can cure: a network
// error, or an answer with the status 408, 429 or 5xx.
type transientError struct {
	err error
	// wait is the time the server asked for with Retry-After. It counts
	// only when asked is true.
	wait  time.Duration
	asked bool
}

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

// backoff returns the wait before the next try after the given number of
// failures in a row. The random part keeps many clients that failed at the
// same moment from coming back at the same moment.
func (c *Client) backoff(failures int) time.Duration {
	wait := backoffBase
	for i := 1; i < failures && wait < backoffMax; i++ {
		wait *= 2
	}
	wait = min(wait, backoffMax)
	half := wait / 2
	return half + time.Duration(c.jitter()*float64(half))
}

// waitToRetry sleeps before the next try, after the given number of
// failures in a row. It returns an error when the tries are used up, when
// the server asks for a wait that is too long to sleep through, and when
// ctx ends.
func (c *Client) waitToRetry(ctx context.Context, shown string, failures int, cause *transientError) error {
	if failures > maxRetries {
		return fmt.Errorf("stopped after %d failures in a row: %w", failures, cause.err)
	}
	wait := c.backoff(failures)
	if cause.asked {
		if cause.wait > maxRetryAfter {
			return &RateLimitError{URL: shown, RetryAt: c.now().Add(cause.wait)}
		}
		wait = max(wait, cause.wait)
	}
	c.log.Info("fetch: try again", "url", shown, "failures", failures, "wait", wait, "reason", cause.err)
	return c.sleep(ctx, wait)
}

// retryAfter reads a Retry-After header: a number of seconds, or a date.
func retryAfter(header http.Header, now time.Time) (time.Duration, bool) {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}
		// A day is longer than any wait the package sleeps through, and
		// the cap keeps the product below the largest Duration.
		return time.Duration(min(seconds, 24*60*60)) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(at.Sub(now), 0), true
	}
	return 0, false
}

// statusError returns the error for an answer whose status the package
// cannot use. The error is transient for the statuses that a second try can
// cure.
func (c *Client) statusError(shown string, resp *http.Response) error {
	err := &HTTPError{URL: shown, StatusCode: resp.StatusCode}
	switch status := resp.StatusCode; {
	case status == http.StatusRequestTimeout, status == http.StatusTooManyRequests, status >= 500 && status <= 599:
		wait, asked := retryAfter(resp.Header, c.now())
		return &transientError{err: err, wait: wait, asked: asked}
	}
	return err
}
