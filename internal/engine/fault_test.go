package engine

import (
	"strings"
	"testing"
)

// TestPlainReason keeps the texts that are plain words, and drops every text
// that could hold a path, a quote, a control character or a long part of a
// request.
func TestPlainReason(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"the first real text", "mistral5: mistral5 stream_step: an illegal memory access was encountered",
			"mistral5: mistral5 stream_step: an illegal memory access was encountered"},
		{"the second real text", "mistral5: mistral5 prompt bf16: cuBLAS status 14",
			"mistral5: mistral5 prompt bf16: cuBLAS status 14"},
		{"surrounding space is cut", "  an illegal memory access  ", "an illegal memory access"},
		{"a bare file name is kept", "model.gguf", "model.gguf"},
		{"a windows path", `model C:\models\x.gguf failed`, ""},
		{"a unix path", "model /srv/models/x failed", ""},
		{"a quote", `the engine said "no"`, ""},
		{"an apostrophe", "the engine can't read it", ""},
		{"a backquote", "the engine `x` failed", ""},
		{"a tab", "the engine\tfailed", ""},
		{"a non-ASCII letter", "the engine failed on é", ""},
		{"161 characters", strings.Repeat("a", 161), ""},
		{"160 characters", strings.Repeat("a", 160), strings.Repeat("a", 160)},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PlainReason(tc.text); got != tc.want {
				t.Errorf("PlainReason(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}
