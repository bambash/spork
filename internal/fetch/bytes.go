package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
)

// MaxBytesSize is the largest MaxSize that Bytes accepts: 64 MiB. The file
// is held in memory, so a larger one belongs to Download.
const MaxBytesSize = 64 << 20

// BytesRequest names a small file to read into memory.
type BytesRequest struct {
	// URL is the address of the file. It must use https.
	URL string

	// MaxSize is the largest size that is accepted. It must be set, because
	// the file is held in memory: a request without it is refused with
	// ErrNoSizeBound before anything is sent. A value above MaxBytesSize is
	// refused with ErrBytesTooLarge, also before anything is sent.
	MaxSize int64

	// Header holds extra request headers, such as a token. They go to the
	// server of URL only, as the headers of a DownloadRequest do. The
	// package sets User-Agent and Accept-Encoding itself, and drops them
	// and the range headers from Header.
	Header http.Header
}

// Bytes returns the content of a small file, such as a manifest, a list of
// checksums or a signature file. It writes nothing to the disk.
//
// Bytes checks the size and nothing else. The caller verifies the content,
// or uses it to verify another file.
//
// The address rules, the redirect rules and the rules for the headers of
// the caller are those of Download. A network error and an answer with the
// status 408, 429 or 5xx are tried again as Download does it, at most five
// times. Each try has the ReadTimeout of the Client as the time limit for
// the request and its answer. A try that passes the limit ends the call.
//
// A file that is larger than MaxSize gives a *TooLargeError.
func (c *Client) Bytes(ctx context.Context, req BytesRequest) ([]byte, error) {
	u, err := c.parseURL(req.URL)
	if err != nil {
		return nil, fmt.Errorf("read a file: %w", err)
	}
	shown := redact(u)
	if req.MaxSize <= 0 {
		return nil, fmt.Errorf("read %s: %w", shown, ErrNoSizeBound)
	}
	if req.MaxSize > MaxBytesSize {
		return nil, fmt.Errorf("read %s: %w", shown, ErrBytesTooLarge)
	}
	secret := req.Header.Clone()
	for _, name := range []string{"User-Agent", "Accept-Encoding", "Range", "If-Range"} {
		secret.Del(name)
	}

	for failures := 1; ; failures++ {
		data, err := c.bytesOnce(ctx, u, shown, secret, req.MaxSize)
		if err == nil {
			return data, nil
		}
		var transient *transientError
		if ctx.Err() != nil || !errors.As(err, &transient) {
			return nil, fmt.Errorf("read %s: %w", shown, err)
		}
		if err := c.waitToRetry(ctx, shown, failures, transient); err != nil {
			return nil, fmt.Errorf("read %s: %w", shown, err)
		}
	}
}

// bytesOnce sends one request and reads its answer into memory.
func (c *Client) bytesOnce(ctx context.Context, u *url.URL, shown string, secret http.Header, maxSize int64) ([]byte, error) {
	readCtx, cancel := context.WithTimeout(ctx, c.readTimeout)
	defer cancel()

	// Without this header the Go client asks for gzip and unpacks the
	// body, and the size that the server states is then not the size of
	// what arrives.
	own := http.Header{"Accept-Encoding": {"identity"}}
	resp, err := c.get(readCtx, u, own, secret)
	if err != nil {
		return nil, c.slowAnswer(ctx, readCtx, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode != http.StatusOK:
		return nil, c.statusError(shown, resp)
	case isCoded(resp.Header):
		// The bytes of a coded body are not the bytes of the file.
		return nil, errors.New("the server sent the file in a content coding that was not asked for")
	case resp.ContentLength > maxSize:
		return nil, &TooLargeError{URL: shown, Max: maxSize}
	}
	// One byte more than the limit shows that the file is too large.
	limit := maxSize
	if limit < math.MaxInt64 {
		limit++
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	switch {
	case err != nil && readCtx.Err() != nil:
		return nil, c.slowAnswer(ctx, readCtx, err)
	case err != nil:
		return nil, &transientError{err: fmt.Errorf("read the file: %w", err)}
	case int64(len(data)) > maxSize:
		return nil, &TooLargeError{URL: shown, Max: maxSize}
	}
	return data, nil
}
