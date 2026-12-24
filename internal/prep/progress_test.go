package prep

import (
	"path/filepath"
	"testing"
)

func TestParseLine(t *testing.T) {
	out := filepath.Join(t.TempDir(), "y.basalt")
	tests := []struct {
		name string
		in   string
		want Line
	}{
		{"section row", "  gguf                                          9.500 GiB      1234 MB/s",
			Line{Kind: LineSection, Section: "gguf", Bytes: 10200547328}},
		{"section row with inf", "  gguf                                          1.000 GiB       inf MB/s",
			Line{Kind: LineSection, Section: "gguf", Bytes: 1 << 30}},
		{"section row with ANSI codes", "\x1b[33m  gguf                                          9.500 GiB      1234 MB/s\x1b[0m",
			Line{Kind: LineSection, Section: "gguf", Bytes: 10200547328}},
		{"done line", "done: 12 sections, 30.500 GiB, 1200.0 s -> " + out,
			Line{Kind: LineDone, Text: out}},
		{"part line", "part y-01.basalt  1234 bytes",
			Line{Kind: LinePart, Text: "y-01.basalt", Bytes: 1234}},
		{"error line", "convert: missing input: x",
			Line{Kind: LineError, Text: "missing input: x"}},
		{"usage error of the converter", "convert.py: error: the following arguments are required: --out",
			Line{Kind: LineError, Text: "the following arguments are required: --out"}},
		{"traceback end with a file error", "FileNotFoundError: [Errno 2] No such file or directory: 'x'",
			Line{Kind: LineError, Text: "FileNotFoundError: [Errno 2] No such file or directory: 'x'"}},
		{"traceback end with a dotted exception", "numpy.exceptions.ExampleError: x",
			Line{Kind: LineError, Text: "numpy.exceptions.ExampleError: x"}},
		{"traceback end with a lower-case error", "struct.error: unpack requires a buffer of 8 bytes",
			Line{Kind: LineError, Text: "struct.error: unpack requires a buffer of 8 bytes"}},
		{"a bare word error stays free text", "error: x",
			Line{Kind: LineOther, Text: "error: x"}},
		{"traceback end with no message", "MemoryError",
			Line{Kind: LineError, Text: "MemoryError"}},
		{"traceback header stays free text", "Traceback (most recent call last):",
			Line{Kind: LineOther, Text: "Traceback (most recent call last):"}},
		{"warning line", "WARNING: packs converted yourself are significantly slower than the official .basalt files",
			Line{Kind: LineWarning, Text: "packs converted yourself are significantly slower than the official .basalt files"}},
		{"stage line", "reading the source GGUFs ...",
			Line{Kind: LineStage, Text: "reading the source GGUFs ..."}},
		{"free text", "hello there",
			Line{Kind: LineOther, Text: "hello there"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseLine(tt.in)
			if got != tt.want {
				t.Errorf("ParseLine = %+v, want %+v", got, tt.want)
			}
		})
	}
}
