package fleet

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/engine"
)

func TestFailureDetail(t *testing.T) {
	const secret = "pretend-key-0123456789abcdef0123"
	key := engine.NewSecret(secret)
	tests := []struct {
		name string
		tail []string
		want string
	}{
		{"no lines", nil, noReasonDetail},
		{"no error line", []string{"INFO loading", `level=ERROR msg="refused setting"`}, noReasonDetail},
		{"a Python exception", []string{"Traceback (most recent call last):", `  File "serve.py", line 1`, "ValueError: the pretend model has no head", "INFO shutting down"}, "ValueError: the pretend model has no head"},
		{"the last error line wins", []string{"RuntimeError: first", "error: second"}, "error: second"},
		{"a logger level", []string{"ERROR 12-19 10:00:00 the pretend engine failed"}, "ERROR 12-19 10:00:00 the pretend engine failed"},
		{"blanks around", []string{"  RuntimeError: padded  "}, "RuntimeError: padded"},
		{"the key", []string{"RuntimeError: the key " + secret + " is wrong"}, "RuntimeError: the key " + engine.Mask + " is wrong"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := failureDetail(key, tt.tail); got != tt.want {
				t.Errorf("failureDetail = %q, want %q", got, tt.want)
			}
		})
	}
	long := failureDetail(key, []string{"RuntimeError: " + strings.Repeat("\u00e9", 400)})
	if len(long) > maxFailureDetail+len("…") || !strings.HasSuffix(long, "…") || !utf8.ValidString(long) {
		t.Errorf("a long line gave %d bytes %q, want at most %d valid bytes that end in …", len(long), long, maxFailureDetail+len("…"))
	}
}
