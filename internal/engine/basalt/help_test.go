package basalt

import (
	"slices"
	"strings"
	"testing"
)

func TestParseHelpRecordedTexts(t *testing.T) {
	engineTable, serverTable := ParseHelp(mainHelp(t)), ParseHelp(serveHelp(t))
	if len(engineTable.Options) != 125 {
		t.Errorf("the engine table has %d options, want 125", len(engineTable.Options))
	}
	if len(serverTable.Options) != 78 {
		t.Errorf("the server table has %d options, want 78", len(serverTable.Options))
	}
	if engineTable.Skipped != 0 || serverTable.Skipped != 0 {
		t.Errorf("skipped lines: engine %d, server %d, want none", engineTable.Skipped, serverTable.Skipped)
	}
	cases := []struct {
		table HelpTable
		name  string
		want  bool
	}{
		// Several names on one line, and one name on several lines.
		{engineTable, "rope-freq-base", true},
		{engineTable, "rope-freq-scale", true},
		{engineTable, "yarn-beta-slow", true},
		{engineTable, "top-k", true},
		{engineTable, "temperature", true},
		{engineTable, "kv", true},
		// A name inside the description of another option is not an option.
		{engineTable, "gpu-plan", true},
		{engineTable, "control-vector", false},
		{engineTable, "serve", true},
		{engineTable, "api-key", false},
		// The negated form and the short flag of the server.
		{serverTable, "grammar", true},
		{serverTable, "no-grammar", true},
		{serverTable, "help", true},
		{serverTable, "h", false},
		{serverTable, "api-key-file", true},
		{serverTable, "max-context", false},
	}
	for _, tc := range cases {
		if got := tc.table.Has(tc.name); got != tc.want {
			t.Errorf("Has(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
	if !hasConfigCheck(mainHelp(t)) {
		t.Error("the recorded top-level help names the command config check")
	}
}

func TestParseHelpLineEndsAndOrder(t *testing.T) {
	text := mainHelp(t)
	lf := ParseHelp(text)
	crlf := ParseHelp(strings.ReplaceAll(text, "\n", "\r\n"))
	if !slices.Equal(lf.Options, crlf.Options) || lf.Skipped != crlf.Skipped {
		t.Error("a help text with CRLF line ends reads differently from one with LF")
	}
	if lf.Options[0] != "model" {
		t.Errorf("the table starts with %q, want the first option of the text", lf.Options[0])
	}
	seen := map[string]bool{}
	for _, name := range lf.Options {
		if seen[name] {
			t.Errorf("the table holds %q twice", name)
		}
		seen[name] = true
	}
}

func TestParseHelpUnknownAndBroken(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		want        []string
		wantSkipped int
	}{
		{"empty", "", nil, 0},
		{"prose", "usage: nothing here\n\nThis is a help text of another kind.\n   indented more\n", nil, 0},
		{"binary junk", "\x00\x01\x02\n  \xff\xfe\n", nil, 0},
		{"one option", "options:\n  --alpha N   the alpha\n", []string{"alpha"}, 0},
		{"a line with a dash and no name", "  -x\n  --\n  ---three\n  --UPPER\n  --a_b\n  --ok\n", []string{"ok"}, 5},
		{"a short flag with a long one", "  -h, --help  show\n", []string{"help"}, 0},
		{"a description that names an option", "  --alpha N  works with --beta only\n", []string{"alpha"}, 0},
		{"a repeated name", "  --kv fp16\n  --kv int8\n", []string{"kv"}, 0},
		{"a trailing dash", "  --alpha-  x\n", nil, 1},
		{"a double dash inside", "  --al--pha  x\n", nil, 1},
		{"a very long line", "  --" + strings.Repeat("a", 100000) + "  x\n", []string{strings.Repeat("a", 100000)}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseHelp(tc.text)
			if !slices.Equal(got.Options, tc.want) {
				t.Errorf("options = %q, want %q", got.Options, tc.want)
			}
			if got.Skipped != tc.wantSkipped {
				t.Errorf("skipped = %d, want %d", got.Skipped, tc.wantSkipped)
			}
		})
	}
}

func TestParseHelpTruncatedText(t *testing.T) {
	// A help text cut in the middle of a line still gives the options before
	// the cut and never fails.
	text := serveHelp(t)
	cut := ParseHelp(text[:len(text)/2])
	if len(cut.Options) == 0 || len(cut.Options) >= len(ParseHelp(text).Options) {
		t.Errorf("a cut text gives %d options", len(cut.Options))
	}
}
