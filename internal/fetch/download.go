package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	// partSuffix and sideSuffix name the two files that a download keeps
	// beside its destination until it is complete: the bytes, and what is
	// known about the file on the server.
	partSuffix = ".part"
	sideSuffix = ".part.json"

	// lockSuffix names the file beside the destination whose lock marks a
	// running download across processes. The call removes it when it ends.
	lockSuffix = ".part.lock"

	// maxRestarts is how often one call starts again from zero because the
	// file on the server changed.
	maxRestarts = 3

	// progressEvery is the shortest time between two progress calls.
	progressEvery = 250 * time.Millisecond

	// copyBuffer is the size of the buffer between the network and the disk.
	copyBuffer = 256 << 10
)

// errStalled is the cause that ends an attempt whose body stopped arriving.
var errStalled = errors.New("the server stopped sending")

// ErrResumeUnknown says that a part file is there and that Spork cannot read
// what it knows about it. Nothing was changed. A later call can go on.
var ErrResumeUnknown = errors.New("the state of an earlier download cannot be read")

// DownloadRequest names a file to download and says how to check it.
type DownloadRequest struct {
	// URL is the address of the file. It must use https.
	URL string

	// Dest is the path of the finished file. Its folder must exist. While
	// the download is not complete, the bytes are in Dest+".part" and
	// Dest+".part.json" says which file on the server they belong to. While
	// a call runs, Dest+".part.lock" holds its lock.
	Dest string

	// SHA256 is the expected SHA-256 of the file as hexadecimal text. Leave
	// it empty when it is not known. A request must set SHA256 or Verify,
	// or set Unverified: without one of the three it is refused with
	// ErrNoCheck.
	SHA256 string

	// Size is the exact size of the file in bytes, or 0 when it is not
	// known. A request must set Size or MaxSize: without a bound a server
	// can send data until the disk is full, so such a request is refused
	// with ErrNoSizeBound before anything is sent.
	Size int64

	// MaxSize is the largest size that is accepted, or 0 when Size is the
	// bound. Set it when the exact size is not known, as for a manifest.
	MaxSize int64

	// Unverified says that no check of the file is wanted. That is right
	// for a file that is itself a proof, such as a signature file, and for
	// a file that a later step verifies before it is used. It is never
	// right for a file that is unpacked or run. A request that sets it
	// together with SHA256 or Verify is refused.
	Unverified bool

	// Header holds extra request headers, such as a token. They go to the
	// server of URL only. A redirect to another scheme, host or port does
	// not get them. The package sets User-Agent, Accept-Encoding, Range and
	// If-Range itself, and drops them from Header.
	Header http.Header

	// Progress, when set, gets the number of bytes on the disk and the size
	// of the file, which is -1 while it is not known. Download calls it
	// from its own goroutine: when a body starts, at most a few times a
	// second while the body arrives, and when the last byte is written.
	Progress func(done, total int64)

	// Verify, when set, checks the complete file before it gets its final
	// name. path is the part file, and Verify must not change it. When
	// Verify returns an error, the file is deleted and Download returns
	// that error. Use it for a check that Download cannot make itself, such
	// as a signature.
	//
	// Verify must prove the content, by a signature or a hash. After a
	// resume whose answer carried no validator, this function alone decides
	// that the parts of the file belong together, so a check of the form only
	// (a size, a header) is not enough.
	Verify func(ctx context.Context, path string) error
}

// DownloadResult describes a finished download.
type DownloadResult struct {
	// Path is the destination.
	Path string
	// Size is the size of the file in bytes.
	Size int64
	// SHA256 is the SHA-256 of the file as lower-case hexadecimal text.
	SHA256 string
	// Resumed is the number of bytes that an earlier call left in the part
	// file and that this call kept.
	Resumed int64
}

// partState is the content of the side file.
type partState struct {
	// URL is the address without its query string. It is for people who
	// read the file. URLSHA256 covers the whole address and decides whether
	// the part file belongs to a request.
	URL       string `json:"url"`
	URLSHA256 string `json:"url_sha256"`
	// ETag and LastModified are the validators of the file on the server.
	// ETag is empty unless the server gave a strong one.
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	// Size is the size of the whole file, or -1 when the server did not
	// state it.
	Size int64 `json:"size"`
	// Synced is the number of bytes of the part file that were flushed to
	// the disk. After a crash or a power cut the file can be longer and
	// hold bytes that were never written, so a resume starts here.
	Synced int64 `json:"synced"`
	// Unproven is true when the part file holds bytes of an answer that
	// did not say which version of the file it was. Only a check of the
	// whole file can then show that the parts belong together.
	Unproven bool `json:"unproven,omitempty"`
}

// validator returns the value for an If-Range header: the entity tag, or
// else the date of the last change. It is empty when the server gave
// neither, and then nothing can prove that a later answer is the same file.
func (s partState) validator() string {
	if s.ETag != "" {
		return s.ETag
	}
	return s.LastModified
}

// proof is what an answer says about the version of the file that a part
// file holds.
type proof int

const (
	// fileChanged: the answer carries a validator, and it is not the saved
	// one.
	fileChanged proof = iota
	// fileSame: the answer repeats the saved validator.
	fileSame
	// fileUnproven: the answer carries no validator, so it says nothing.
	fileUnproven
)

// compare reports what an answer says about the version of the file that
// the part file holds. Only an answer that repeats the saved validator
// proves that it is the same version. A weak entity tag counts as no
// validator, here as everywhere in the package.
func (s partState) compare(h http.Header) proof {
	switch {
	case s.ETag != "" && h.Get("ETag") == s.ETag:
		return fileSame
	case s.ETag == "" && s.LastModified != "" && h.Get("Last-Modified") == s.LastModified:
		return fileSame
	case strongETag(h.Get("ETag")) == "" && h.Get("Last-Modified") == "":
		return fileUnproven
	}
	return fileChanged
}

// restartError says that the bytes on the disk cannot be joined with what
// the server sends now, so the download starts again from zero.
type restartError struct {
	reason string
	// keepMark is true when the file on the server is not known to have
	// changed: only the way to ask for it does. The start from zero then
	// does not count as a change of the file, and the bytes that arrive
	// are progress only past the most that the part file held before.
	keepMark bool
}

func (e *restartError) Error() string { return e.reason }

// Download gets the file of req and gives it its final name only after
// every check passed.
//
// A request names its size bound and its check. Without Size or MaxSize the
// error is ErrNoSizeBound, and without SHA256, Verify or Unverified it is
// ErrNoCheck. Both come before anything is sent.
//
// The bytes go to a part file. When a part file of an earlier call exists
// for the same address, Download asks the server for the rest only, with a
// Range header and an If-Range header that holds the validator the server
// gave before (a strong ETag, or else Last-Modified). When the server sends
// the whole file instead, or its validator changed, Download starts again
// from zero. Bytes of two versions of a file are never joined on the word
// of the server alone.
//
// An answer with a part of the file must repeat that validator. A server
// that leaves it out proves nothing. For an Unverified request Download
// then gets the whole file without ranges. For a request with SHA256 or
// Verify it takes the bytes, because the check of the whole file decides:
// when that check fails after such an answer, Download deletes the bytes
// and gets the file once more from zero before it fails.
//
// The SHA-256 covers the whole file, with the bytes of earlier calls. A
// file with the wrong hash or the wrong size, or one that Verify refuses,
// is deleted: it never exists at the destination. The error is then a
// *HashMismatchError, a *SizeMismatchError, a *TooLargeError, or the error
// of Verify.
//
// Download measures the free space of the destination folder before the
// first byte and each time it saves how far it got. When less would remain
// than the SpaceMargin of the Client, the error is a *NoSpaceError and the
// part file stays.
//
// A network error and an answer with the status 408, 429 or 5xx are tried
// again, with a wait that grows and has a random part, and never before the
// time of a Retry-After header. Download tries again at most five times in
// a row; a failure after the download got further than before starts the
// count again. Another status from 400 on is not tried again: the error is
// an *HTTPError. When the server asks for a wait of more than two minutes,
// the error is a *RateLimitError.
//
// When the file on the server changes while the download runs, Download
// starts again from zero, at most three times in one call.
//
// When ctx ends, Download stops at once and returns the error of ctx. The
// part file stays, and so it does after any other failure that is not a
// failed check. A later call with the same address and destination goes on
// from there. A part file that no later call can go on from is deleted:
// that is one from a server that gave no strong ETag and no Last-Modified
// date older than its answer.
//
// Redirects are followed, at most ten. Every hop must use https. The error
// for another address is in the chain of ErrInsecureURL.
//
// One download to a destination runs at a time, in one Client, across
// Clients and across processes. A second call for the same destination
// returns ErrDownloadRunning at once: it does not wait. The lock is the file
// Dest+".part.lock", which the call removes when it ends. The system
// releases the lock of a process that ends, also by a crash, and a lock
// file that such a process left does not block a later call.
func (c *Client) Download(ctx context.Context, req DownloadRequest) (DownloadResult, error) {
	t, err := c.newTransfer(req)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("download: %w", err)
	}
	release, err := c.claim(req.Dest)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("download %s: %w", t.shown, err)
	}
	defer release()
	unlock, err := c.lockAcross(req.Dest+lockSuffix, ErrDownloadRunning)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("download %s: %w", t.shown, err)
	}
	defer unlock()

	sum, err := t.run(ctx)
	if err != nil {
		return DownloadResult{}, fmt.Errorf("download %s: %w", t.shown, err)
	}
	return DownloadResult{Path: req.Dest, Size: t.written, SHA256: sum, Resumed: t.resumed}, nil
}

// claim marks dest as the target of a running download in this Client. It
// answers before the lock across processes touches the disk.
func (c *Client) claim(dest string) (release func(), err error) {
	key, err := filepath.Abs(dest)
	if err != nil {
		return nil, fmt.Errorf("resolve the destination: %w", err)
	}
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, running := c.active[key]; running {
		return nil, ErrDownloadRunning
	}
	c.active[key] = struct{}{}
	return func() {
		c.mu.Lock()
		delete(c.active, key)
		c.mu.Unlock()
	}, nil
}

// transfer is the state of one call of Download.
type transfer struct {
	c      *Client
	req    DownloadRequest
	url    *url.URL
	shown  string // the address without its query string
	urlSum string // the SHA-256 of the whole address
	want   string // the expected SHA-256 in lower case, or empty
	part   string
	side   string

	file    *os.File
	opened  bool // open is done: written and hash describe the part file
	hash    hash.Hash
	written int64 // bytes in the part file; hash has seen all of them
	total   int64 // the size of the whole file, or -1
	state   partState
	resumed int64
	discard bool // the part file failed a check and must go

	// best is the most bytes that the part file held for the file as the
	// server has it now. Only an attempt that passes it made progress. A
	// server that gives no validator, or that has no ranges, sends the file
	// from zero each time, so the bytes of one attempt alone say nothing.
	best int64
	// restarts counts how often the call started from zero because the
	// server had another file than the part file.
	restarts int

	// partial is true while the body of the answer is a range of the file.
	// Such a body ends where the server chose, which need not be the end
	// of the file.
	partial bool
	// noRanges is true after the server showed that its ranges cannot be
	// used. The call then asks for the whole file only.
	noRanges bool
	// secondTry is true after the one new download from zero that follows
	// a failed check of bytes that the server did not prove.
	secondTry bool
	// spaceUnknown is true after the free space could not be measured. It
	// is not asked for again in this call.
	spaceUnknown bool

	lastSync   time.Time
	lastReport time.Time
}

func (c *Client) newTransfer(req DownloadRequest) (*transfer, error) {
	u, err := c.parseURL(req.URL)
	if err != nil {
		return nil, err
	}
	if req.Dest == "" {
		return nil, errors.New("the request names no destination")
	}
	want := strings.ToLower(req.SHA256)
	if want != "" && !isSHA256Hex(want) {
		return nil, errors.New("the expected SHA-256 is not 64 hexadecimal digits")
	}
	checked := want != "" || req.Verify != nil
	switch {
	case req.Size < 0 || req.MaxSize < 0:
		return nil, errors.New("the expected size and the size limit must not be negative")
	case req.Size == 0 && req.MaxSize == 0:
		return nil, ErrNoSizeBound
	case !checked && !req.Unverified:
		return nil, ErrNoCheck
	case checked && req.Unverified:
		return nil, errors.New("the request sets Unverified together with a check")
	}
	// A Range header of the caller would make the server send a part of
	// the file as if it were all of it.
	req.Header = req.Header.Clone()
	for _, name := range []string{"User-Agent", "Accept-Encoding", "Range", "If-Range"} {
		req.Header.Del(name)
	}
	sum := sha256.Sum256([]byte(req.URL))
	return &transfer{
		c:      c,
		req:    req,
		url:    u,
		shown:  redact(u),
		urlSum: hex.EncodeToString(sum[:]),
		want:   want,
		part:   req.Dest + partSuffix,
		side:   req.Dest + sideSuffix,
		hash:   sha256.New(),
		total:  -1,
	}, nil
}

// run does the whole download and returns the SHA-256 of the file.
func (t *transfer) run(ctx context.Context) (sum string, err error) {
	defer func() {
		if err != nil && !t.discard {
			// Whatever stopped the call, the bytes it got are worth
			// keeping for the next one.
			t.persist()
		}
		// finish closed the file of a download that succeeded. After a
		// failure, the error of the close adds nothing.
		_ = t.closeFile()
		if err != nil {
			t.cleanUp()
		}
	}()
	if err := t.open(ctx); err != nil {
		return "", err
	}
	t.opened = true
	for {
		if err := t.fetch(ctx); err != nil {
			return "", err
		}
		sum, err := t.finish(ctx)
		if err == nil || !t.discard || !t.state.Unproven || t.secondTry {
			return sum, err
		}
		// The part file holds bytes that the server did not prove to be
		// of one version. The file on the server can still be the right
		// one, so the failed check is not the last word.
		t.c.log.Info("fetch: the file failed its check after a resume without proof, start once from zero", "url", t.shown, "reason", err)
		if err := t.startOver(); err != nil {
			return "", err
		}
	}
}

// startOver empties the part file after a failed check, for the one new
// download from zero.
func (t *transfer) startOver() error {
	t.secondTry, t.discard = true, false
	if t.file == nil {
		file, err := os.OpenFile(t.part, os.O_RDWR|os.O_CREATE, 0o644)
		if err != nil {
			return fmt.Errorf("open the part file: %w", err)
		}
		t.file = file
	}
	return t.reset()
}

// verified reports whether the request names a check of the whole file.
func (t *transfer) verified() bool {
	return t.want != "" || t.req.Verify != nil
}

// expected returns the size of the whole file as the server stated it, or
// else as the request states it. It is -1 when neither did.
func (t *transfer) expected() int64 {
	switch {
	case t.total >= 0:
		return t.total
	case t.req.Size > 0:
		return t.req.Size
	}
	return -1
}

// cleanUp runs after a failed call. It deletes a part file that failed a
// check and one that no later call can use. Any other part file stays, so
// that a later call can go on from it.
func (t *transfer) cleanUp() {
	if !t.discard && !t.useless() {
		return
	}
	for _, path := range []string{t.part, t.side} {
		if err := removeFile(path); err != nil {
			t.c.log.Warn("fetch: a file of a failed download stays behind", "error", err)
		}
	}
}

// useless reports whether no later call can go on from the part file: it
// is empty, or it is not complete and the server gave nothing that can
// prove to a later call that it still has the same file.
func (t *transfer) useless() bool {
	info, err := os.Stat(t.part)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true
	case err != nil:
		// A part file that cannot be read may still hold the bytes of an
		// earlier call, so it stays.
		return false
	case info.Size() == 0:
		return true
	}
	if !t.opened {
		// The call did not get as far as reading the part file, so it
		// knows nothing about it.
		return false
	}
	complete := t.state.Size >= 0 && t.state.Synced == t.state.Size
	return t.state.validator() == "" && !complete
}

// open opens the part file and decides where the download starts: after the
// bytes of an earlier call, or at zero.
func (t *transfer) open(ctx context.Context) error {
	offset, err := t.resumeOffset()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(t.part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("open the part file: %w", err)
	}
	t.file = file
	if offset > 0 {
		err := t.hashExisting(ctx, offset)
		if err == nil {
			t.written, t.resumed = offset, offset
			t.c.log.Info("fetch: go on with a part file", "url", t.shown, "offset", offset)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.c.log.Warn("fetch: the part file cannot be read, start from zero", "url", t.shown, "error", err)
	}
	return t.reset()
}

// resumeOffset returns the number of bytes of the part file that this call
// can keep. It returns 0 when a file is missing or damaged, because nothing
// can then prove the bytes. It returns ErrResumeUnknown when a file is there
// and cannot be read: the bytes may still be good, so nothing is changed.
func (t *transfer) resumeOffset() (int64, error) {
	info, err := os.Stat(t.part)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, t.unknown(err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, nil
	}
	var state partState
	if err := t.c.readSide(t.side, &state); err != nil {
		var decode *store.DecodeError
		if errors.Is(err, fs.ErrNotExist) || errors.As(err, &decode) {
			return 0, nil
		}
		return 0, t.unknown(err)
	}
	// The side file is data from the disk. A value that the package would
	// not have written is a reason to start from zero.
	state.ETag = strongETag(state.ETag)
	state.LastModified = httpDate(state.LastModified)
	complete := state.Size >= 0 && state.Synced == state.Size
	switch {
	case state.URLSHA256 != t.urlSum:
		return 0, nil
	case state.Synced <= 0 || state.Synced > info.Size():
		return 0, nil
	case state.Size >= 0 && state.Synced > state.Size:
		return 0, nil
	case state.validator() == "" && !complete:
		return 0, nil
	case state.Unproven && !t.verified():
		// An earlier call took bytes that the server did not prove, and
		// counted on a check that this call does not make.
		return 0, nil
	}
	t.state = state
	t.total = state.Size
	return state.Synced, nil
}

// unknown logs the cause of a file that cannot be read and returns
// ErrResumeUnknown. The log holds the cause without the path of the file.
func (t *transfer) unknown(cause error) error {
	var pathErr *fs.PathError
	if errors.As(cause, &pathErr) {
		cause = pathErr.Err
	}
	t.c.log.Warn("fetch: the state of an earlier download cannot be read, so the part file stays", "url", t.shown, "error", cause)
	return ErrResumeUnknown
}

// hashExisting cuts the part file to offset bytes and feeds them to the
// hash. It leaves the file position at offset.
func (t *transfer) hashExisting(ctx context.Context, offset int64) error {
	if err := t.file.Truncate(offset); err != nil {
		return err
	}
	if _, err := t.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	n, err := copyContext(ctx, t.hash, io.LimitReader(t.file, offset))
	if err != nil {
		return err
	}
	if n != offset {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// reset empties the part file and forgets what is known about the file on
// the server. It deletes the side file first, so that the saved validators
// can never be read together with bytes of another version.
func (t *transfer) reset() error {
	if err := removeFile(t.side); err != nil {
		return fmt.Errorf("delete the state of the earlier download: %w", err)
	}
	if err := t.file.Truncate(0); err != nil {
		return fmt.Errorf("empty the part file: %w", err)
	}
	if _, err := t.file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("empty the part file: %w", err)
	}
	t.hash.Reset()
	t.written, t.resumed, t.total = 0, 0, -1
	t.state = partState{Size: -1}
	return nil
}

// restart empties the part file because the server has another file than
// the part file holds, or gave an answer that proves nothing. Progress
// counts from zero again. restart fails when the call did this too often: a
// file that changes with every request never arrives.
func (t *transfer) restart(reason string) error {
	t.restarts++
	if t.restarts > maxRestarts {
		return fmt.Errorf("started from zero %d times and stopped: %s", maxRestarts, reason)
	}
	t.c.log.Info("fetch: start from zero", "url", t.shown, "reason", reason)
	if err := t.reset(); err != nil {
		return err
	}
	t.best = 0
	return nil
}

// fetch asks the server until the part file holds the whole file.
func (t *transfer) fetch(ctx context.Context) error {
	if t.resumed > 0 && t.total >= 0 && t.written == t.total {
		// An earlier call got every byte and stopped before the rename.
		if t.asExpected() {
			t.report(true)
			return nil
		}
		// That call got another file than this call expects: the file on
		// the server changed since. Its bytes are no proof of a bad
		// server, so ask again before any check fails.
		t.c.log.Info("fetch: the complete part file is not the expected file, start from zero", "url", t.shown)
		if err := t.reset(); err != nil {
			return err
		}
	}
	if err := t.checkSpace(); err != nil {
		return err
	}
	failures := 0
	t.best = t.written
	for {
		done, err := t.attempt(ctx)
		if done {
			t.total = t.written
			t.report(true)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		progress := t.written > t.best
		if progress {
			t.best = t.written
		}

		var restart *restartError
		var transient *transientError
		switch {
		case errors.As(err, &restart):
			if restart.keepMark {
				t.c.log.Info("fetch: start from zero", "url", t.shown, "reason", restart.reason)
				err = t.reset()
			} else {
				err = t.restart(restart.reason)
			}
			if err != nil {
				return err
			}
			continue
		case err == nil && progress:
			// The server sent a part of what was asked for and ended the
			// body in order. Ask for the next part.
			continue
		case err == nil:
			transient = &transientError{err: errors.New("the server sent no new bytes")}
		case !errors.As(err, &transient):
			return err
		}

		if progress {
			failures = 0
		}
		failures++
		if err := t.c.waitToRetry(ctx, t.shown, failures, transient); err != nil {
			return err
		}
	}
}

// asExpected reports whether the bytes in the part file have the size and
// the SHA-256 of the request, and are within its size limit.
func (t *transfer) asExpected() bool {
	switch {
	case t.req.Size > 0 && t.written != t.req.Size:
		return false
	case t.req.MaxSize > 0 && t.written > t.req.MaxSize:
		return false
	}
	return t.want == "" || hex.EncodeToString(t.hash.Sum(nil)) == t.want
}

// attempt sends one request and writes its body to the part file. done is
// true when the part file holds the whole file.
func (t *transfer) attempt(ctx context.Context) (done bool, err error) {
	if t.written > 0 && (t.noRanges || t.state.validator() == "") {
		// Nothing can prove that the server still has the file these
		// bytes came from, or its ranges cannot be used.
		if err := t.reset(); err != nil {
			return false, err
		}
	}

	// The watchdog of copyBody ends the attempt through this context.
	attemptCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	// Without this header the Go client asks for gzip and unpacks the body.
	// The ranges and the size of the answer would then not be those of the
	// file.
	own := http.Header{"Accept-Encoding": {"identity"}}
	ranged := t.written > 0
	if ranged {
		own.Set("Range", "bytes="+strconv.FormatInt(t.written, 10)+"-")
		own.Set("If-Range", t.state.validator())
	}
	t.c.log.Debug("fetch: request", "url", t.shown, "offset", t.written)
	resp, err := t.c.get(attemptCtx, t.url, own, t.req.Header)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	t.c.log.Debug("fetch: answer", "url", t.shown, "status", resp.StatusCode, "length", resp.ContentLength)

	switch status := resp.StatusCode; {
	case (status == http.StatusOK || status == http.StatusPartialContent) && isCoded(resp.Header):
		// The bytes of a coded body are not the bytes of the file.
		err = errors.New("the server sent the file in a content coding that was not asked for")
	case status == http.StatusOK:
		err = t.startWhole(resp, ranged)
	case status == http.StatusPartialContent && ranged:
		err = t.startRest(resp)
	case status == http.StatusRequestedRangeNotSatisfiable && ranged:
		err = &restartError{reason: "the server cannot send the rest of the file"}
	default:
		err = t.c.statusError(t.shown, resp)
	}
	if err != nil {
		return false, err
	}
	return t.copyBody(attemptCtx, cancel, resp.Body)
}

// startWhole prepares for a body that holds the whole file.
func (t *transfer) startWhole(resp *http.Response, ranged bool) error {
	if err := t.checkSize(resp.ContentLength); err != nil {
		return err
	}
	if ranged {
		// The server sent all of the file, so the bytes on the disk are of
		// no use. When the answer repeats the validator, the file is the
		// same and the server has no ranges. Otherwise the file changed.
		t.c.log.Info("fetch: the server sent the whole file, start from zero", "url", t.shown)
		if t.state.compare(resp.Header) == fileSame {
			if err := t.reset(); err != nil {
				return err
			}
		} else if err := t.restart("the file on the server changed"); err != nil {
			return err
		}
	}
	t.partial = false
	t.total = resp.ContentLength
	t.state = partState{
		URL:          t.shown,
		URLSHA256:    t.urlSum,
		ETag:         strongETag(resp.Header.Get("ETag")),
		LastModified: strongLastModified(resp.Header),
		Size:         t.total,
	}
	if err := t.checkSpace(); err != nil {
		return err
	}
	if err := t.saveState(); err != nil {
		return fmt.Errorf("write the state of the download: %w", err)
	}
	return nil
}

// startRest prepares for a body that holds the file from the byte that was
// asked for. Any doubt about the answer starts the download again.
func (t *transfer) startRest(resp *http.Response) error {
	start, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
	if !ok || start != t.written {
		return &restartError{reason: "the server sent another range than the one asked for"}
	}
	switch t.state.compare(resp.Header) {
	case fileSame:
	case fileUnproven:
		if !t.verified() {
			// Nothing would catch bytes of another version. The server
			// gives no proof in the next answer either, so the call
			// stops asking for ranges.
			t.noRanges = true
			return &restartError{reason: "the server did not say which version of the file it sent", keepMark: true}
		}
		// The check of the whole file decides whether these bytes belong
		// to the bytes on the disk.
		if !t.state.Unproven {
			t.c.log.Info("fetch: the server did not say which version of the file it sent, the check of the file decides", "url", t.shown)
		}
		t.state.Unproven = true
	default:
		return &restartError{reason: "the file on the server changed"}
	}
	if total >= 0 && t.state.Size >= 0 && total != t.state.Size {
		return &restartError{reason: "the size of the file on the server changed"}
	}
	if total >= 0 {
		if err := t.checkSize(total); err != nil {
			return err
		}
		t.total = total
		t.state.Size = total
	}
	if t.expected() < 0 {
		// The body ends where the server chose, and nothing says where
		// the file ends. A file cut at the end of a range would pass for
		// the whole file.
		t.noRanges = true
		return &restartError{reason: "the server sent a range without the size of the file", keepMark: true}
	}
	t.partial = true
	return t.checkSpace()
}

// checkSize compares the size that the server states with the request.
func (t *transfer) checkSize(total int64) error {
	switch {
	case total < 0:
		return nil
	case t.req.Size > 0 && total != t.req.Size:
		t.discard = true
		return &SizeMismatchError{URL: t.shown, Want: t.req.Size, Got: total}
	case t.req.MaxSize > 0 && total > t.req.MaxSize:
		t.discard = true
		return &TooLargeError{URL: t.shown, Max: t.req.MaxSize}
	}
	return nil
}

// checkSpace compares the bytes that are still to come with the free space
// of the destination folder. It runs before the request, before the first
// byte of each body, and at each save of the progress: other programs fill
// the disk while the download runs. While the size of the file is not
// known, only the margin must be free.
func (t *transfer) checkSpace() error {
	if t.spaceUnknown {
		return nil
	}
	var rest uint64
	if expected := t.expected(); expected > t.written {
		rest = uint64(expected - t.written)
	}
	measured, err := t.c.checkSpace(filepath.Dir(t.req.Dest), rest)
	t.spaceUnknown = !measured
	return err
}

// copyBody writes a body to the part file. done is true when the part file
// then holds the whole file. cancel ends the request when no byte arrives
// for the stall time of the Client.
func (t *transfer) copyBody(ctx context.Context, cancel context.CancelCauseFunc, body io.Reader) (done bool, err error) {
	watchdog := time.AfterFunc(t.c.stallTimeout, func() { cancel(errStalled) })
	defer watchdog.Stop()

	t.lastSync = t.c.now()
	t.report(true)
	buf := make([]byte, copyBuffer)
	for {
		// Only the wait for the network counts, not the time of the disk.
		watchdog.Reset(t.c.stallTimeout)
		n, readErr := body.Read(buf)
		watchdog.Stop()
		if n > 0 {
			if err := t.write(buf[:n]); err != nil {
				return false, err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if expected := t.expected(); expected >= 0 && t.written == expected {
				// Every byte of the file arrived before the connection
				// failed. Another request could only be refused.
				return true, nil
			}
			cause := readErr
			if errors.Is(context.Cause(ctx), errStalled) {
				cause = fmt.Errorf("%w for %s", errStalled, t.c.stallTimeout)
			}
			return false, &transientError{err: fmt.Errorf("read the file: %w", cause)}
		}
	}
	// The body ended in order. A whole file ends with its body. A range
	// ends where the server chose, so only the size says whether the file
	// is complete.
	if t.partial {
		expected := t.expected()
		return expected >= 0 && t.written >= expected, nil
	}
	return t.total < 0 || t.written >= t.total, nil
}

// write appends p to the part file and to the hash.
func (t *transfer) write(p []byte) error {
	end := t.written + int64(len(p))
	switch {
	case t.total >= 0 && end > t.total:
		t.discard = true
		return &SizeMismatchError{URL: t.shown, Want: t.total, Got: end}
	case t.req.Size > 0 && end > t.req.Size:
		t.discard = true
		return &SizeMismatchError{URL: t.shown, Want: t.req.Size, Got: end}
	case t.req.MaxSize > 0 && end > t.req.MaxSize:
		t.discard = true
		return &TooLargeError{URL: t.shown, Max: t.req.MaxSize}
	}
	if _, err := t.file.Write(p); err != nil {
		return fmt.Errorf("write the part file: %w", err)
	}
	t.hash.Write(p)
	t.written = end
	if now := t.c.now(); now.Sub(t.lastSync) >= t.c.syncEvery {
		t.lastSync = now
		t.persist()
		if err := t.checkSpace(); err != nil {
			return err
		}
	}
	t.report(false)
	return nil
}

// report calls the progress function of the request, at most once in
// progressEvery unless force is set.
func (t *transfer) report(force bool) {
	if t.req.Progress == nil {
		return
	}
	now := t.c.now()
	if !force && now.Sub(t.lastReport) < progressEvery {
		return
	}
	t.lastReport = now
	t.req.Progress(t.written, t.expected())
}

// persist flushes the part file to the disk and records in the side file
// how many bytes are safe. It does its best and returns nothing: when it
// fails, a later call goes on from an earlier byte or from zero.
func (t *transfer) persist() {
	if t.file == nil || !t.opened || t.state.URLSHA256 == "" {
		return
	}
	if err := t.file.Sync(); err != nil {
		t.c.log.Debug("fetch: the part file cannot be flushed", "error", err)
		return
	}
	t.state.Synced = t.written
	if err := t.saveState(); err != nil {
		t.c.log.Debug("fetch: the state of the download cannot be written", "error", err)
	}
}

func (t *transfer) saveState() error {
	return store.WriteJSON(t.side, t.state, 0o600)
}

func (t *transfer) closeFile() error {
	if t.file == nil {
		return nil
	}
	err := t.file.Close()
	t.file = nil
	return err
}

// finish checks the complete part file and gives it its final name.
func (t *transfer) finish(ctx context.Context) (string, error) {
	if t.req.Size > 0 && t.written != t.req.Size {
		t.discard = true
		return "", &SizeMismatchError{URL: t.shown, Want: t.req.Size, Got: t.written}
	}
	sum := hex.EncodeToString(t.hash.Sum(nil))
	if t.want != "" && sum != t.want {
		t.discard = true
		return "", &HashMismatchError{URL: t.shown, Want: t.want, Got: sum}
	}

	if err := t.file.Sync(); err != nil {
		return "", fmt.Errorf("flush the part file: %w", err)
	}
	// Record that every byte is safe. If a later step fails, the next call
	// finds a complete part file and does not ask the server again.
	t.state.Size, t.state.Synced = t.written, t.written
	if err := t.saveState(); err != nil {
		t.c.log.Debug("fetch: the state of the download cannot be written", "error", err)
	}
	if err := t.closeFile(); err != nil {
		return "", fmt.Errorf("close the part file: %w", err)
	}

	if t.req.Verify != nil {
		if err := t.req.Verify(ctx, t.part); err != nil {
			// A check that the context cut short has not failed.
			t.discard = ctx.Err() == nil
			return "", fmt.Errorf("check the file: %w", err)
		}
	}
	if err := renameOver(t.part, t.req.Dest); err != nil {
		return "", fmt.Errorf("give the file its final name: %w", err)
	}
	if err := removeFile(t.side); err != nil {
		t.c.log.Debug("fetch: the state of a finished download stays behind", "error", err)
	}
	return sum, nil
}

// parseContentRange reads a Content-Range header of the form
// "bytes <first>-<last>/<size>". size is -1 when the header gives "*".
func parseContentRange(value string) (first, size int64, ok bool) {
	rest, found := strings.CutPrefix(value, "bytes ")
	if !found {
		return 0, 0, false
	}
	span, sizeText, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, false
	}
	firstText, lastText, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, false
	}
	first, ok = parseDecimal(firstText)
	last, okLast := parseDecimal(lastText)
	if !ok || !okLast || last < first {
		return 0, 0, false
	}
	if sizeText == "*" {
		return first, -1, true
	}
	size, ok = parseDecimal(sizeText)
	if !ok || size <= last {
		return 0, 0, false
	}
	return first, size, true
}

// parseDecimal reads a number that has digits only, as HTTP writes sizes.
func parseDecimal(text string) (int64, bool) {
	if text == "" || len(text) > 18 {
		return 0, false
	}
	var n int64
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(text[i]-'0')
	}
	return n, true
}

// strongETag returns tag when it is a strong entity tag, and "" otherwise.
// A weak tag (W/"...") does not promise the same bytes, so it cannot guard
// a resume.
func strongETag(tag string) string {
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return ""
	}
	for i := 1; i < len(tag)-1; i++ {
		if c := tag[i]; c == '"' || c < 0x21 || c == 0x7f {
			return ""
		}
	}
	return tag
}

// strongLastModified returns the Last-Modified date of an answer when it
// can guard a resume, and "" otherwise. The date counts in seconds, so a
// file that changes twice in one second keeps its date. The date proves
// "the same bytes" only when the server sent the answer at least a second
// after it.
func strongLastModified(h http.Header) string {
	value := h.Get("Last-Modified")
	modified, err := http.ParseTime(value)
	if err != nil {
		return ""
	}
	sent, err := http.ParseTime(h.Get("Date"))
	if err != nil || sent.Sub(modified) < time.Second {
		return ""
	}
	return value
}

// isCoded reports whether an answer has a content coding, such as gzip.
func isCoded(h http.Header) bool {
	coding := h.Get("Content-Encoding")
	return coding != "" && !strings.EqualFold(coding, "identity")
}

// httpDate returns value when it is a date in a form of HTTP, and ""
// otherwise.
func httpDate(value string) string {
	if _, err := http.ParseTime(value); err != nil {
		return ""
	}
	return value
}

// isSHA256Hex reports whether text is 64 lower-case hexadecimal digits.
func isSHA256Hex(text string) bool {
	if len(text) != sha256.Size*2 {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// copyContext copies src to dst until src ends or ctx does.
func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, copyBuffer)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return written, err
			}
			written += int64(n)
		}
		if readErr == io.EOF {
			return written, nil
		}
		if readErr != nil {
			return written, readErr
		}
	}
}
