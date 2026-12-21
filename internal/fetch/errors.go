package fetch

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

var (
	// ErrOffline is the error of Releases when the Offline switch is set and
	// the cache holds no answer for the feed.
	ErrOffline = errors.New("update checks are off and the cache holds no answer")

	// ErrInsecureURL is in the chain of the error for an address that the
	// package refuses: a scheme other than https, a redirect to such an
	// address, or an address that holds a user name.
	ErrInsecureURL = errors.New("address refused")

	// ErrDownloadRunning is the error of Download when another download to
	// the same destination runs: in this Client, in another Client, or in
	// another process.
	ErrDownloadRunning = errors.New("a download to this destination is running")

	// ErrUnpackRunning is the error of ExtractZip and ExtractZipFiles when
	// another unpack into the same folder runs, in this process or in
	// another one.
	ErrUnpackRunning = errors.New("an unpack into this folder is running")

	// ErrNoSizeBound is in the chain of the error for a request that sets
	// neither Size nor MaxSize. Without one of them a server can send data
	// until the disk or the memory is full, so the request is refused
	// before anything is sent.
	ErrNoSizeBound = errors.New("the request has no size bound: set Size or MaxSize")

	// ErrBytesTooLarge is in the chain of the error for a BytesRequest whose
	// MaxSize is above MaxBytesSize. It comes before anything is sent.
	ErrBytesTooLarge = errors.New("the size limit of the request is above MaxBytesSize")

	// ErrNoCheck is in the chain of the error for a DownloadRequest that
	// sets none of SHA256, Verify and Unverified. A file that nothing
	// checks must be the choice of the caller, not an oversight.
	ErrNoCheck = errors.New("the request names no check: set SHA256 or Verify, or set Unverified")

	// ErrBadSignature is in the chain of every error of VerifyMinisign that
	// means "this signature does not prove this message": another key, a
	// changed message, a changed trusted comment, a signature that cannot be
	// read, or a kind of signature that the package does not accept.
	ErrBadSignature = errors.New("signature refused")

	// ErrNoAsset is in the chain of the error of PickAsset when no name
	// fits the pattern.
	ErrNoAsset = errors.New("no asset fits the pattern")

	// ErrAmbiguousAsset is in the chain of the error of PickAsset when more
	// than one name fits the pattern.
	ErrAmbiguousAsset = errors.New("more than one asset fits the pattern")
)

// HTTPError is an answer whose status the package cannot use.
type HTTPError struct {
	// URL is the address that gave the answer, without its query string.
	URL string
	// StatusCode is the status of the answer.
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s answered %d %s", e.URL, e.StatusCode, http.StatusText(e.StatusCode))
}

// RateLimitError says that the server asked the client to wait. Releases
// returns it for a rate-limit answer, together with the cached answer when
// there is one. Download returns it when the server asks for a wait that is
// too long to sleep through, and keeps the part file for a later call.
type RateLimitError struct {
	// URL is the address that gave the answer, without its query string.
	URL string
	// RetryAt is the time after which a new request can succeed. It is the
	// zero time when the server gave none.
	RetryAt time.Time
}

func (e *RateLimitError) Error() string {
	if e.RetryAt.IsZero() {
		return fmt.Sprintf("%s limits requests; try again later", e.URL)
	}
	return fmt.Sprintf("%s limits requests; try again after %s", e.URL, e.RetryAt.UTC().Format(time.RFC3339))
}

// HashMismatchError says that a downloaded file does not have the expected
// SHA-256. The file was deleted and is not at the destination.
type HashMismatchError struct {
	// URL is the address of the file, without its query string.
	URL string
	// Want and Got are SHA-256 hashes as lower-case hexadecimal text.
	Want, Got string
}

func (e *HashMismatchError) Error() string {
	return fmt.Sprintf("the SHA-256 of %s is %s, want %s", e.URL, e.Got, e.Want)
}

// SizeMismatchError says that a file does not have the expected size. Any
// bytes of it were deleted and it is not at the destination.
type SizeMismatchError struct {
	// URL is the address of the file, without its query string.
	URL string
	// Want is the expected size and Got the size that the server stated or
	// sent, in bytes.
	Want, Got int64
}

func (e *SizeMismatchError) Error() string {
	return fmt.Sprintf("the size of %s is %d bytes, want %d", e.URL, e.Got, e.Want)
}

// TooLargeError says that a file is larger than the MaxSize of its request.
// Any bytes of it were deleted and it is not at the destination.
type TooLargeError struct {
	// URL is the address of the file, without its query string.
	URL string
	// Max is the limit of the request, in bytes.
	Max int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s is larger than the limit of %d bytes", e.URL, e.Max)
}

// NoSpaceError says that a folder has too little free space for a download
// or for the content of an archive. Download returns it before the first
// byte, or while the file is written when the space runs out: the part file
// then stays for a later call. ExtractZip returns it before it writes.
type NoSpaceError struct {
	// Dir is the folder that was measured.
	Dir string
	// Need is the number of bytes that are still to be written, plus the
	// margin of the Client. Free is the number of free bytes.
	Need, Free uint64
}

func (e *NoSpaceError) Error() string {
	return fmt.Sprintf("%s has %d bytes free, and %d are needed with the margin", e.Dir, e.Free, e.Need)
}
