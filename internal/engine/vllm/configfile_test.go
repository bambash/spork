package vllm

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/engine"
)

// readConfig reads a config file as the server does, for the subset of YAML
// that the writer emits, and returns the arguments that
// FlexibleArgumentParser.load_config_file makes of it: a true bool gives the
// bare flag, a false bool gives nothing here, and every other scalar gives the
// flag and str(value). It follows PyYAML: a double-quoted scalar is a text, a
// bare scalar that looks like a number is a number, and the only escapes of a
// double-quoted scalar that it knows are the ones the reader below lists. It
// fails on anything else, so a writer that emits a text that PyYAML would read
// another way fails the test.
func readConfig(t *testing.T, content string) []string {
	t.Helper()
	if !isASCII(content) {
		t.Fatalf("the file is not ASCII: %q", content)
	}
	var args []string
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if line == "{}" {
			continue
		}
		key, rest, ok := readQuoted(line)
		if !ok || !strings.HasPrefix(rest, ": ") {
			t.Fatalf("line %q is not a quoted key and a value", line)
		}
		if seen[key] {
			t.Fatalf("key %q twice", key)
		}
		seen[key] = true
		value := rest[2:]
		if strings.HasPrefix(value, `"`) {
			text, after, ok := readQuoted(value)
			if !ok || after != "" {
				t.Fatalf("line %q holds a broken text", line)
			}
			args = append(args, "--"+key, text)
			continue
		}
		switch value {
		case "true":
			args = append(args, "--"+key)
		case "false":
		default:
			// PyYAML reads an int or a float and Python writes str(): both
			// give back the digits for what the writer emits.
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				t.Fatalf("line %q holds a bare scalar that is no number: %q", line, value)
			}
			args = append(args, "--"+key, value)
		}
	}
	return args
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || (s[i] < ' ' && s[i] != '\n') || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// readQuoted reads a double-quoted scalar at the start of s and returns its
// text and what follows.
func readQuoted(s string) (text, rest string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	var out []rune
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			return string(out), s[i+1:], true
		case c != '\\':
			out = append(out, rune(c))
		default:
			i++
			if i >= len(s) {
				return "", "", false
			}
			switch s[i] {
			case '\\', '"':
				out = append(out, rune(s[i]))
			case 'x', 'u', 'U':
				n := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[i]]
				if i+n >= len(s) {
					return "", "", false
				}
				code, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
				if err != nil || !utf8.ValidRune(rune(code)) {
					return "", "", false
				}
				out = append(out, rune(code))
				i += n
			default:
				return "", "", false
			}
		}
	}
	return "", "", false
}

// textCases are the texts that a value can hold. Every one must come back
// from the reader as the same text, and as a text: "true" and "123" are not
// a boolean and a number.
func textCases() []string {
	return []string{
		"plain",
		"123", "-123", "1.5", "1e3", ".5", "0x1F", "0o17", "1_000", "+1", ".inf", ".nan", "1:30",
		"true", "false", "True", "FALSE", "null", "Null", "~", "yes", "no", "on", "off", "y", "n", "=", "<<",
		"2001-01-01", "2001-01-01 10:00:00",
		"a: b", "a:b", "key: value: more", "a #b", "#leading", " # x", "a, b", "[1, 2]", "{a: 1}", `{"cpu_offload": false}`,
		`say "hi"`, `"`, `""`, `'`, `it's`, `back\slash`, `dir\sub\file`, `ends with a backslash\`, `\\`, `\n`, `\x41`,
		"x-dash", "a - b", "- not a list", "? not a key", "! tag", "& anchor", "* alias", "| block", "> fold", "% directive", "@at", "`tick",
		" leading blank", "trailing blank ", "  ", " ",
		"caf\u00e9", "\u4e2d\u6587 text", "emoji \U0001F600 end", "\u00ff", "\u0100", "\uffff", "\U0010FFFF",
		"tab\there", "line\nfeed", "carriage\rreturn", "nul\x00byte", "bell\x07", "esc\x1b[0m", "del\x7f", "next\u0085line", "sep\u2028sep", "para\u2029sep", "bom\ufeffmark", "rtl\u202eover",
		"---", "...", "--- a", "# comment only",
		"", "a\u00a0b",
	}
}

func TestRenderConfigTexts(t *testing.T) {
	for _, text := range textCases() {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			content := renderConfig(engine.Options{"some-option": engine.String(text)})
			got := readConfig(t, content)
			want := []string{"--some-option", text}
			if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
				t.Fatalf("file %q reads as %q, want %q", content, got, want)
			}
		})
	}
	long := strings.Repeat("a", engine.MaxValueLen)
	got := readConfig(t, renderConfig(engine.Options{"x": engine.String(long)}))
	if len(got) != 2 || got[1] != long {
		t.Error("a text of the longest length does not come back")
	}
}

func TestRenderConfigKeys(t *testing.T) {
	// YAML reads the bare keys on, off, yes, no, y and n as booleans. The
	// writer quotes a key, so each one reads as its text.
	keys := []string{"on", "off", "yes", "no", "true", "null", "max-model-len", "a1", "x"}
	for _, key := range keys {
		got := readConfig(t, renderConfig(engine.Options{key: engine.Int(1)}))
		if len(got) != 2 || got[0] != "--"+key || got[1] != "1" {
			t.Errorf("key %q reads as %q", key, got)
		}
	}
}

func TestRenderConfigNumbersAndSwitches(t *testing.T) {
	tests := []struct {
		name  string
		value engine.Value
		want  []string
	}{
		{"zero", engine.Int(0), []string{"--n", "0"}},
		{"negative", engine.Int(-1), []string{"--n", "-1"}},
		{"large", engine.Int(9007199254740993), []string{"--n", "9007199254740993"}},
		{"fraction", engine.Float(0.92), []string{"--n", "0.92"}},
		{"small", engine.Float(0.00001), []string{"--n", "0.00001"}},
		{"whole float is a whole number", engine.Float(16), []string{"--n", "16"}},
		{"a very large float", engine.Float(1e22), []string{"--n", "10000000000000000000000"}},
		{"true", engine.Bool(true), []string{"--n"}},
		{"false", engine.Bool(false), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := readConfig(t, renderConfig(engine.Options{"n": tt.value}))
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderConfigIsDeterministicAndOrdered(t *testing.T) {
	opts := engine.Options{
		"zeta": engine.Int(1), "alpha": engine.String("a"), "mid": engine.Float(0.5), "beta": engine.Bool(true),
	}
	first := renderConfig(opts)
	for range 20 {
		if renderConfig(opts) != first {
			t.Fatal("two renders differ")
		}
	}
	want := configHeader + "\"alpha\": \"a\"\n\"beta\": true\n\"mid\": 0.5\n\"zeta\": 1\n"
	if first != want {
		t.Fatalf("got %q, want %q", first, want)
	}
}

func TestRenderConfigEmpty(t *testing.T) {
	got := renderConfig(engine.Options{})
	if got != configHeader+"{}\n" {
		t.Fatalf("got %q", got)
	}
	if args := readConfig(t, got); len(args) != 0 {
		t.Fatalf("an empty file gives arguments %q", args)
	}
	if renderConfig(nil) != got {
		t.Fatal("nil options differ from empty options")
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/" + name
	if os.Getenv("SPORK_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs:\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

func TestConfigGoldenFiles(t *testing.T) {
	plain := engine.Options{
		"max-model-len":          engine.Int(32768),
		"gpu-memory-utilization": engine.Float(0.9),
		"kv-cache-dtype":         engine.String("fp8"),
		"attention-backend":      engine.String("TRITON_ATTN"),
	}
	golden(t, "config-plain.golden.yaml", renderConfig(plain))

	all := engine.Options{
		"an-int":          engine.Int(-42),
		"a-float":         engine.Float(0.125),
		"a-bool":          engine.Bool(true),
		"a-bool-off":      engine.Bool(false),
		"a-text":          engine.String("plain"),
		"a-number-text":   engine.String("123"),
		"a-boolean-text":  engine.String("true"),
		"a-colon-text":    engine.String("a: b # c"),
		"a-quote-text":    engine.String(`say "hi" \ bye`),
		"a-json-text":     engine.String(`{"cpu_offload": false}`),
		"a-trailing-text": engine.String("end "),
		"a-unicode-text":  engine.String("caf\u00e9 \u4e2d \U0001F600"),
		"on":              engine.Int(1),
	}
	golden(t, "config-all-types.golden.yaml", renderConfig(all))
}

// TestStructuredTextInConfigFile: a canonical JSON value with the characters
// that YAML reads as syntax is written as one double-quoted scalar. The repository
// has no YAML parser, so the test compares the exact bytes. Each escape is the
// one that YAML's double-quoted form and PyYAML read back as the same text.
func TestStructuredTextInConfigFile(t *testing.T) {
	spec := engine.JSONSpec{MaxBytes: 1024, MaxDepth: 1, MaxKeys: 8, Open: &engine.OpenKeys{KeyPattern: `^[a-z]$`, Scalars: true}}
	// The engine refuses a backslash and a control character inside a JSON
	// value, so the escapes of the file are tested on plain text below.
	typed := `{"b": "- \"q\" yes null", "a": "x: y # {{z}}", "d": "caf\u00e9 \u4e2d"}`
	canonical, err := spec.Canonical(typed)
	if err != nil {
		t.Fatal(err)
	}
	got := renderConfig(engine.Options{"conf": engine.String(canonical)})
	want := configHeader + `"conf": "{\"a\":\"x: y # {{z}}\",\"b\":\"- \\\"q\\\" yes null\",\"d\":\"caf\xE9 \u4E2D\"}"` + "\n"
	if got != want {
		t.Errorf("config file\n got %q\nwant %q", got, want)
	}

	// A real line break and a tab are escapes of their own, and a text that
	// looks like a number, a boolean, a null or a list stays text.
	cases := map[string]string{
		"a\nb":         `"a\x0Ab"`,
		"line\\nbreak": `"line\\nbreak"`,
		"a\tb":         `"a\x09b"`,
		"-x":           `"-x"`,
		"yes":          `"yes"`,
		"null":         `"null"`,
		"~":            `"~"`,
		"{{x}}":        `"{{x}}"`,
		"12":           `"12"`,
		"\u00e9":       `"\xE9"`,
		"\u4e2d":       `"\u4E2D"`,
		"\U0001F600":   `"\U0001F600"`,
	}
	for text, quoted := range cases {
		if got := quoteYAML(text); got != quoted {
			t.Errorf("quoteYAML(%q) = %s, want %s", text, got, quoted)
		}
	}
}
