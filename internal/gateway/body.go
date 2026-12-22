package gateway

import (
	"errors"
	"io"
	"sync"
)

const (
	// firstChunk is the size of the first chunk of a body. Each chunk after
	// it is as large as the body so far, up to largestChunk.
	firstChunk   = 8 << 10
	largestChunk = 256 << 10
)

const (
	// smallBody is the largest body that can use the reserve of the budget.
	// A long prompt of text fits. A body with images is often larger.
	smallBody = 1 << 20
	// reserveShare is the part of the budget that only small bodies can use:
	// one part in reserveShare.
	reserveShare = 8
)

// errBodyClosed is what a read of a body returns after the body is closed.
var errBodyClosed = errors.New("the request body is closed")

// bodyBudget counts the bytes of the request bodies that the gateway holds.
// It has one limit for all requests together.
type bodyBudget struct {
	mu    sync.Mutex
	used  int64
	limit int64
	// reserve is the part of the limit that a large body cannot use.
	reserve int64
}

// take charges n bytes. A large body can use the limit less the reserve. A
// small body can use all of the limit. It returns false, and charges nothing,
// when the bytes would pass its ceiling.
func (b *bodyBudget) take(n int64, small bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	ceiling := b.limit
	if !small {
		ceiling -= b.reserve
	}
	if b.used+n > ceiling {
		return false
	}
	b.used += n
	return true
}

// give returns n bytes that were charged.
func (b *bodyBudget) give(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= n
}

// heldBody is a request body in chunks. Read gives each chunk back to the
// budget once the caller has read it, so a reply that runs on holds no
// prompt. The transport can still read while the request ends, so mu guards
// the chunks.
type heldBody struct {
	budget *bodyBudget
	// size is the number of bytes in the chunks.
	size   int64
	mu     sync.Mutex
	chunks [][]byte
	off    int
	closed bool
}

// Read copies the next bytes of the body into p. It returns io.EOF after the
// last chunk, and errBodyClosed after Close.
func (b *heldBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, errBodyClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	if len(b.chunks) == 0 {
		return 0, io.EOF
	}
	cur := b.chunks[0]
	n := copy(p, cur[b.off:])
	b.off += n
	if b.off == len(cur) {
		// The chunk is read whole. Its memory goes back now.
		b.budget.give(int64(cap(cur)))
		b.chunks[0] = nil
		b.chunks = b.chunks[1:]
		b.off = 0
	}
	return n, nil
}

// Close drops the bytes that are not read yet and gives their chunks back.
// It can be called again. The gateway closes every body when its request
// ends, whatever the end.
func (b *heldBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	for i, c := range b.chunks {
		b.budget.give(int64(cap(c)))
		b.chunks[i] = nil
	}
	b.chunks = nil
	b.off = 0
	return nil
}
