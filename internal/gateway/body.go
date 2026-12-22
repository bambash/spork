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

// adjust changes the bytes in use by delta, which can be negative. It has
// no limit: a change of a body that is held is small (see heldBody.replace),
// and a refusal here would drop a request that was admitted.
func (b *bodyBudget) adjust(delta int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used += delta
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

// replace puts text in the place of the bytes from..to of a body that nobody
// has read yet. The budget follows the change: Read and Close give back the
// capacity of each chunk, so the budget is set to the capacity of the new
// chunks. The parts that are kept are cut with a full slice expression, so
// each one has the capacity of its own bytes, and the spare capacity of a
// split chunk is not charged twice. The budget therefore grows by at most
// len(text), and the change is never refused. size follows the change, so the
// content length of the forwarded request is right.
func (b *heldBody) replace(from, to int64, text []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || from < 0 || to < from || to > b.size {
		return
	}
	before := capOf(b.chunks)
	out := appendRange(nil, b.chunks, 0, from)
	if len(text) > 0 {
		// A made slice has the capacity of its length. An append would round it up.
		t := make([]byte, len(text))
		copy(t, text)
		out = append(out, t)
	}
	out = appendRange(out, b.chunks, to, b.size)
	b.chunks = out
	b.size += int64(len(text)) - (to - from)
	b.budget.adjust(capOf(out) - before)
}

// appendRange appends the bytes lo..hi of the chunks to out, as slices of the
// chunks. A slice has the capacity of its own bytes, so a part of a chunk
// does not count the rest of the chunk again. An empty part is not appended.
func appendRange(out [][]byte, chunks [][]byte, lo, hi int64) [][]byte {
	var start int64
	for _, c := range chunks {
		end := start + int64(len(c))
		a, z := max(lo, start), min(hi, end)
		if a < z {
			out = append(out, c[a-start:z-start:z-start])
		}
		start = end
	}
	return out
}

// capOf returns the sum of the capacities of the chunks.
func capOf(chunks [][]byte) int64 {
	var n int64
	for _, c := range chunks {
		n += int64(cap(c))
	}
	return n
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
