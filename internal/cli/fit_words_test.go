package cli

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// fitTableFile is the string table of the workbench, read from the package
// folder of the tests.
const fitTableFile = "../../web/src/strings/table.ts"

// fitTableLine matches one entry of the table. The value may start on the
// line after its key.
var fitTableLine = regexp.MustCompile(`(?m)^  "([^"]+)":\s*("(?:[^"\\]|\\.)*"),$`)

// fitTableUnused lists the keys of the fit that the command does not show. The
// command line does not use them, so the coverage test skips them. Remove a
// key when the command gets its text.
var fitTableUnused = map[string]bool{
	"serve.fit.checking":         true,
	"serve.fit.trail.title":      true,
	"serve.fit.trail.intro":      true,
	"serve.fit.trail.sum":        true,
	"serve.fit.trail.tightAbove": true,
	"serve.fit.trail.unknown":    true,
	"serve.fit.trail.termSource": true,
}

// readFitTable returns the entries of the workbench table and the entries of
// its Linux table. It fails when the layout of the file changed, so that a
// change of the layout cannot pass the tests silently.
func readFitTable(t *testing.T) (map[string]string, map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(fitTableFile)
	if err != nil {
		t.Fatalf("read the string table: %v", err)
	}
	text := string(raw)
	split := strings.Index(text, "export const linuxTable")
	if split < 0 {
		t.Fatal("the string table has no linuxTable")
	}
	main := fitTableEntries(t, text[:split])
	linux := fitTableEntries(t, text[split:])
	count := 0
	for key := range main {
		if strings.HasPrefix(key, "serve.fit.") {
			count++
		}
	}
	if count < 90 {
		t.Fatalf("the string table holds %d serve.fit. keys, want at least 90", count)
	}
	return main, linux
}

// fitTableEntries decodes the entries that match fitTableLine in one part of
// the table.
func fitTableEntries(t *testing.T, part string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, m := range fitTableLine.FindAllStringSubmatch(part, -1) {
		value, err := strconv.Unquote(m[2])
		if err != nil {
			t.Fatalf("decode the text of %q: %v", m[1], err)
		}
		out[m[1]] = value
	}
	return out
}

// fitNamedWord is one text of the command with the name of its map.
type fitNamedWord struct {
	name string
	word fitWord
}

// allFitWords returns every text of the command, with the name of its map.
func allFitWords() []fitNamedWord {
	var out []fitNamedWord
	add := func(name string, words map[string]fitWord) {
		for code, w := range words {
			out = append(out, fitNamedWord{name: name + "[" + code + "]", word: w})
		}
	}
	add("fitLabelWords", fitLabelWords)
	add("fitLimitNames", fitLimitNames)
	add("fitLimitLines", fitLimitLines)
	add("fitReasonLines", fitReasonLines)
	add("fitStepLines", fitStepLines)
	add("fitUnavailableLines", fitUnavailableLines)
	add("fitBasisLines", fitBasisLines)
	add("fitStatusWords", fitStatusWords)
	add("fitSourceWords", fitSourceWords)
	add("fitTermWords", fitTermWords)
	add("fitPlanLines", fitPlanLines)
	add("fitSettingSources", fitSettingSources)
	add("fitLines", fitLines)
	return out
}

// TestFitWordsMatchTheWorkbench checks that each text equals the text of its
// key in the string table, and that each Linux text equals the Linux table.
// A text with own set is left out on purpose.
func TestFitWordsMatchTheWorkbench(t *testing.T) {
	main, linux := readFitTable(t)
	for _, nw := range allFitWords() {
		w := nw.word
		if w.key == "" {
			t.Errorf("%s has no key", nw.name)
			continue
		}
		if w.text == "" {
			t.Errorf("%s has a blank text", nw.name)
		}
		if w.own {
			continue
		}
		want, ok := main[w.key]
		if !ok {
			t.Errorf("%s: key %s is not in the string table", nw.name, w.key)
			continue
		}
		if w.text != want {
			t.Errorf("%s: text = %q, want the table's %q", nw.name, w.text, want)
		}
		if w.linux != "" {
			if linux[w.key] != w.linux {
				t.Errorf("%s: linux = %q, want the Linux table's %q", nw.name, w.linux, linux[w.key])
			}
		}
	}
	withLinux := make(map[string]string)
	for _, nw := range allFitWords() {
		if nw.word.linux != "" {
			withLinux[nw.word.key] = nw.word.linux
		}
	}
	for key, want := range linux {
		if strings.HasPrefix(key, "serve.fit.") && withLinux[key] != want {
			t.Errorf("the Linux table entry %s = %q has no equal Linux text in the command", key, want)
		}
	}
}

// TestFitWordsCoverTheWorkbench checks that each fit key of the string table
// has a text in the command, except the keys that the list fitTableUnused
// names. A new code in the table then fails until the command has its text.
func TestFitWordsCoverTheWorkbench(t *testing.T) {
	main, _ := readFitTable(t)
	used := make(map[string]bool)
	for _, nw := range allFitWords() {
		used[nw.word.key] = true
	}
	for key := range main {
		if !strings.HasPrefix(key, "serve.fit.") && !strings.HasPrefix(key, "serve.launch.source.") {
			continue
		}
		if used[key] || fitTableUnused[key] {
			continue
		}
		t.Errorf("the string table has %s, and the command has no text for it", key)
	}
	for key := range fitTableUnused {
		if _, ok := main[key]; !ok {
			t.Errorf("fitTableUnused names %s, which the string table does not hold", key)
		}
	}
}

// TestFitTextFallsBack checks that a code that the command does not know gets
// the fallback, and that the Linux text is chosen on Linux only.
func TestFitTextFallsBack(t *testing.T) {
	unknownName := fitLines["unknown"]
	unknownLine := fitLines["unknown.line"]
	tests := []struct {
		name     string
		words    map[string]fitWord
		code     string
		system   string
		fallback fitWord
		want     string
	}{
		{"an unknown name", fitLimitNames, "not_a_limit", "windows", unknownName, "Not known"},
		{"an unknown term", fitTermWords, "not_a_term", "linux", unknownName, "Not known"},
		{"an unknown sentence", fitReasonLines, "not_a_reason", "windows", unknownLine, unknownLine.text},
		{"an unknown step", fitStepLines, "not_a_step", "linux", unknownLine, unknownLine.text},
		{"a known Windows name", fitLimitNames, "windows_ram", "windows", unknownName, "Free RAM of Windows"},
		{"a known Linux name", fitLimitNames, "windows_ram", "linux", unknownName, "Free RAM"},
		{"a name without a Linux text", fitLimitNames, "gpu_memory", "linux", unknownName, "GPU memory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fitText(tt.words, tt.code, tt.system, tt.fallback); got != tt.want {
				t.Errorf("fitText = %q, want %q", got, tt.want)
			}
		})
	}
}
