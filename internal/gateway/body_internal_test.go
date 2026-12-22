package gateway

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// HeldBytes returns the bytes of request bodies that g holds. The tests use
// it to show that the budget is back at zero when a request ends.
func HeldBytes(g *Gateway) int64 {
	g.buffers.mu.Lock()
	defer g.buffers.mu.Unlock()
	return g.buffers.used
}

// chargedChunks returns a budget that holds chunks of the given sizes, each
// charged as the gateway charges it, and the body of those chunks.
func chargedChunks(t *testing.T, sizes ...int) (*bodyBudget, *heldBody) {
	t.Helper()
	b := &bodyBudget{limit: 1 << 20}
	held := &heldBody{budget: b}
	for _, n := range sizes {
		c := make([]byte, n)
		for i := range c {
			c[i] = byte(i)
		}
		if !b.take(int64(n)) {
			t.Fatalf("the budget refused a chunk of %d", n)
		}
		held.chunks = append(held.chunks, c)
		held.size += int64(n)
	}
	return b, held
}

// TestHeldBodyGivesItsBytesBack reads a body in three chunks. The budget falls
// as each chunk is read whole, and Close gives back the rest.
func TestHeldBodyGivesItsBytesBack(t *testing.T) {
	b, held := chargedChunks(t, 100, 200, 300)
	buf := make([]byte, 150)
	want := []struct {
		n    int
		used int64
	}{
		{100, 500}, // the first chunk is read whole
		{150, 500}, // half of the second: nothing is given back yet
		{50, 300},  // the rest of the second: it goes back
	}
	for i, w := range want {
		n, err := held.Read(buf)
		if err != nil || n != w.n {
			t.Fatalf("read %d = %d, %v; want %d bytes", i, n, err, w.n)
		}
		if b.used != w.used {
			t.Fatalf("after read %d the budget holds %d, want %d", i, b.used, w.used)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if b.used != 0 {
		t.Fatalf("after Close the budget holds %d, want 0", b.used)
	}
	if err := held.Close(); err != nil || b.used != 0 {
		t.Fatalf("a second Close changed the budget to %d, err %v", b.used, err)
	}
	if _, err := held.Read(buf); !errors.Is(err, errBodyClosed) {
		t.Fatalf("Read after Close = %v, want errBodyClosed", err)
	}
}

// TestHeldBodyEndsWithEOF reads a body to its end: the last read gives io.EOF
// and the budget is back at zero.
func TestHeldBodyEndsWithEOF(t *testing.T) {
	b, held := chargedChunks(t, 8, 16)
	got, err := io.ReadAll(held)
	if err != nil || len(got) != 24 {
		t.Fatalf("ReadAll = %d bytes, %v", len(got), err)
	}
	if b.used != 0 {
		t.Fatalf("the budget holds %d after the end, want 0", b.used)
	}
}

// TestHeldBodyCloseDuringRead reads a body in one goroutine while another
// closes it. Each chunk is given back once: the budget ends at zero, and the
// race detector sees no double return.
func TestHeldBodyCloseDuringRead(t *testing.T) {
	for range 50 {
		sizes := make([]int, 64)
		for i := range sizes {
			sizes[i] = 1 + i*7
		}
		b, held := chargedChunks(t, sizes...)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			buf := make([]byte, 33)
			for {
				if _, err := held.Read(buf); err != nil {
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			_ = held.Close()
		}()
		wg.Wait()
		if b.used != 0 {
			t.Fatalf("the budget holds %d after Close, want 0", b.used)
		}
	}
}

// TestBudgetRefusesWithoutWaiting checks that take charges nothing when the
// bytes would pass the limit.
func TestBudgetRefusesWithoutWaiting(t *testing.T) {
	b := &bodyBudget{limit: 100}
	if !b.take(60) || b.take(41) || b.used != 60 {
		t.Fatalf("used = %d after a refused take", b.used)
	}
	if !b.take(40) || b.used != 100 {
		t.Fatalf("used = %d, want 100", b.used)
	}
	b.give(100)
	if b.used != 0 {
		t.Fatalf("used = %d after give, want 0", b.used)
	}
}

// TestReadBodyHoldsABodyOnce reads bodies of several sizes, with a declared
// length and without one. The gateway charges no more than the body and one
// chunk, and the bytes that come back are the bytes that were sent.
func TestReadBodyHoldsABodyOnce(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 1, 8 << 10, 8<<10 + 1, 3 << 20} {
		for _, length := range []int64{-1, int64(size)} {
			data := bytes.Repeat([]byte{'z'}, size)
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(data))
			r.ContentLength = length
			body, p := g.readBody(httptest.NewRecorder(), r)
			if p != nil {
				t.Fatalf("size %d, length %d: refused: %s", size, length, p.message)
			}
			if held := HeldBytes(g); held < int64(size) || held > int64(size)+largestChunk {
				t.Errorf("size %d, length %d: the budget holds %d", size, length, held)
			}
			got, err := io.ReadAll(body)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("size %d, length %d: read %d bytes, %v", size, length, len(got), err)
			}
			_ = body.Close()
			if held := HeldBytes(g); held != 0 {
				t.Errorf("size %d, length %d: the budget holds %d at the end", size, length, held)
			}
		}
	}
}
