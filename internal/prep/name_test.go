package prep

import (
	"strings"
	"testing"
)

func TestOutputName(t *testing.T) {
	tests := []struct {
		name string
		src  Source
		want string
	}{
		{"split gguf", Source{Kind: SourceGGUF, Path: "/models/DeepSeek-V4.1-Flash-UD-IQ1_M-00001-of-00004.gguf"}, "DeepSeek-V4.1-Flash-UD-IQ1_M"},
		{"plain gguf", Source{Kind: SourceGGUF, Path: "/models/example.gguf"}, "example"},
		{"checkpoint folder with spaces", Source{Kind: SourceCheckpoint, Path: "/library/Example 35B A3B"}, "Example-35B-A3B"},
		{"only dashes", Source{Kind: SourceCheckpoint, Path: "/library/---"}, "model"},
		{"150 letters", Source{Kind: SourceCheckpoint, Path: "/library/" + strings.Repeat("a", 150)}, strings.Repeat("a", 100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OutputName(tt.src); got != tt.want {
				t.Errorf("OutputName = %q, want %q", got, tt.want)
			}
		})
	}
}
