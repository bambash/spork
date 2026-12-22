package gateway

import (
	"io"
	"testing"
)

// heldOf returns a body of the parts, one chunk each, with the capacity that
// the gateway charges: each chunk holds five bytes more than its text. The
// budget is charged for every chunk.
func heldOf(t *testing.T, parts ...string) (*heldBody, *bodyBudget) {
	t.Helper()
	b := &bodyBudget{limit: 1 << 20}
	h := &heldBody{budget: b}
	for _, p := range parts {
		c := make([]byte, len(p), len(p)+5)
		copy(c, p)
		if !b.take(int64(cap(c)), true) {
			t.Fatal("the budget refused a test chunk")
		}
		h.chunks = append(h.chunks, c)
		h.size += int64(len(p))
	}
	return h, b
}

// TestReplaceKeepsTheBudget checks the text and the size of a body after a
// replacement, and that the budget is 0 once the body is read or closed.
func TestReplaceKeepsTheBudget(t *testing.T) {
	tests := []struct {
		name     string
		from, to int64
		text     string
		want     string
	}{
		{"shorter, across chunks", 2, 10, "xyz", "AAxyzCC"},
		{"longer, across chunks", 2, 10, "a-much-longer-text", "AAa-much-longer-textCC"},
		{"inside one chunk", 1, 3, "Q", "AQABBBBCCCC"},
		{"at the start", 0, 4, "start", "startBBBBCCCC"},
		{"at the end", 8, 12, "end", "AAAABBBBend"},
		{"the whole body", 0, 12, "one", "one"},
		{"an insertion", 6, 6, "+", "AAAABB+BBCCCC"},
		{"a removal", 4, 8, "", "AAAACCCC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, b := heldOf(t, "AAAA", "BBBB", "CCCC")
			charged := b.used
			h.replace(tt.from, tt.to, []byte(tt.text))
			if h.size != int64(len(tt.want)) {
				t.Errorf("size = %d, want %d", h.size, len(tt.want))
			}
			// The change charges at most the text more than the body held before.
			if used := b.used; used > charged+int64(len(tt.text)) {
				t.Errorf("budget used = %d after the change, want at most %d (the charge %d plus the text)",
					used, charged+int64(len(tt.text)), charged)
			}
			if used := b.used; used != capOf(h.chunks) {
				t.Errorf("budget used = %d after the change, want the capacity %d", used, capOf(h.chunks))
			}
			got, err := io.ReadAll(h)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("read %q, want %q", got, tt.want)
			}
			if b.used != 0 {
				t.Errorf("budget used = %d after the read, want 0", b.used)
			}
			if err := h.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if b.used != 0 {
				t.Errorf("budget used = %d after the close, want 0", b.used)
			}
		})
	}
}

// TestReplaceThenCloseKeepsTheBudget checks the budget when a body is closed
// before it is read.
func TestReplaceThenCloseKeepsTheBudget(t *testing.T) {
	h, b := heldOf(t, "AAAA", "BBBB")
	h.replace(1, 5, []byte("longer text here"))
	if err := h.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if b.used != 0 {
		t.Errorf("budget used = %d after the close, want 0", b.used)
	}
}
