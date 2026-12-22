package gateway

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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
		if !b.take(int64(n), true) {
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
	if !b.take(60, true) || b.take(41, true) || b.used != 60 {
		t.Fatalf("used = %d after a refused take", b.used)
	}
	if !b.take(40, true) || b.used != 100 {
		t.Fatalf("used = %d, want 100", b.used)
	}
	b.give(100)
	if b.used != 0 {
		t.Fatalf("used = %d after give, want 0", b.used)
	}
}

// TestTheReserveIsForSmallBodies checks that a large body stops at the limit
// less the reserve, and a small body can use all of the limit.
func TestTheReserveIsForSmallBodies(t *testing.T) {
	b := &bodyBudget{limit: 100, reserve: 20}
	if !b.take(80, false) || b.take(1, false) {
		t.Fatalf("large bodies: used = %d, want 80 and a refusal past it", b.used)
	}
	if !b.take(20, true) || b.take(1, true) {
		t.Fatalf("small bodies: used = %d, want the whole limit", b.used)
	}
	b.give(100)
	if !b.take(50, true) {
		t.Fatal("a small body of 50 after a full give was refused")
	}
	if b.take(31, false) {
		t.Errorf("a large body of 31 passed with 50 used, want it refused")
	}
	if !b.take(30, false) || b.used != 80 {
		t.Errorf("used = %d, want a large body of 30 to pass to 80", b.used)
	}
}

// TestReadBodyCountsASmallBody checks which bodies pass when the budget is
// nearly full. A large body needs room above the reserve. A body with no
// length is small until it passes 1 MiB.
func TestReadBodyCountsASmallBody(t *testing.T) {
	const mib = 1 << 20
	tests := []struct {
		name    string
		length  int64 // the declared length; -1 for none
		size    int   // the bytes that the body sends
		refused bool
		// before is the bytes that the budget holds before the body.
		before int64
		// charged is the bytes that a body that passes holds until it is
		// closed. A refused body holds none.
		charged int64
	}{
		{"declared 1 MiB passes", mib, mib, false, 14 * mib, mib},
		{"declared 1 MiB plus one is refused", mib + 1, mib + 1, true, 14 * mib, 0},
		{"no length and 1 MiB passes", -1, mib, false, 14 * mib, mib},
		// The byte past 1 MiB is large. With 14 MiB held there is no room for it.
		{"no length and 1 MiB plus one byte is refused", -1, mib + 1, true, 14 * mib, 0},
		// With room for a large body, the same body is charged 1 MiB plus one
		// byte as small, not 1.25 MiB: this row fails without the border clip.
		{"no length and 1 MiB plus one byte passes with room", -1, mib + 1, false, 12 * mib, mib + 1},
		{"no length and 2 MiB is refused", -1, 2 * mib, true, 14 * mib, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler),
				BodyLimit: 4 * mib, BufferLimit: 16 * mib})
			if err != nil {
				t.Fatal(err)
			}
			// The budget holds 14 MiB: the ceiling for a large body is 14 MiB
			// (16 less the 2 MiB reserve), so a large body has no room.
			g.buffers.used = tt.before
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(make([]byte, tt.size)))
			r.ContentLength = tt.length
			body, p := g.readBody(httptest.NewRecorder(), r)
			if tt.refused {
				if p == nil || p.code != codeGatewayBusy {
					t.Fatalf("readBody = %v, want gateway_busy", p)
				}
				if held := HeldBytes(g); held != tt.before {
					t.Errorf("after the refusal the budget holds %d, want %d", held, tt.before)
				}
				return
			}
			if p != nil {
				t.Fatalf("readBody refused a body that fits: %s", p.message)
			}
			if held := HeldBytes(g); held != tt.before+tt.charged {
				t.Errorf("the budget holds %d, want %d before and %d charged", held, tt.before, tt.charged)
			}
			_ = body.Close()
			if held := HeldBytes(g); held != tt.before {
				t.Errorf("after the close the budget holds %d, want %d", held, tt.before)
			}
		})
	}
}

// TestADefaultBodyOfTheFullSizePasses checks that one body of the full default
// size passes an idle gateway. The buffer limit less its reserve must be larger
// than the body limit for that to hold.
func TestADefaultBodyOfTheFullSizePasses(t *testing.T) {
	g, err := New(Options{Targets: noTargets{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	const size = DefaultBodyLimit
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(make([]byte, size)))
	body, p := g.readBody(httptest.NewRecorder(), r)
	if p != nil {
		t.Fatalf("readBody refused a body of the full size: %s", p.message)
	}
	if body.size != size {
		t.Fatalf("readBody returned %d bytes, want %d", body.size, size)
	}
	_ = body.Close()
	if held := HeldBytes(g); held != 0 {
		t.Errorf("the budget holds %d after the close, want 0", held)
	}
}

// panickingTargets records the bytes that the budget holds when the gateway
// asks for the targets, and then panics. It stands for a handler that fails
// while a body is held.
type panickingTargets struct {
	g    *Gateway
	held int64
}

func (p *panickingTargets) Targets() []Target {
	p.held = HeldBytes(p.g)
	panic("a test panic")
}

// TestAPanicGivesTheBodyBack checks that a panic in a handler gives the body
// back: the budget holds the body while the handler runs, and nothing after
// the panic has unwound.
func TestAPanicGivesTheBodyBack(t *testing.T) {
	targets := &panickingTargets{}
	g, err := New(Options{Targets: targets, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	targets.g = g
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"x","messages":[]}`))
	func() {
		defer func() { _ = recover() }()
		g.Internal().ServeHTTP(httptest.NewRecorder(), req)
	}()
	if targets.held <= 0 {
		t.Fatalf("the budget held %d while the handler ran, want the body", targets.held)
	}
	if held := HeldBytes(g); held != 0 {
		t.Errorf("the budget holds %d after the panic, want 0", held)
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
