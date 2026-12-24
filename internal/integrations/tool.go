package integrations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Format is the format of a settings file.
type Format string

// The formats that the editors change.
const (
	// FormatJSON is strict JSON: no comments and no trailing commas.
	FormatJSON Format = "json"
	// FormatJSONC is JSON with comments and trailing commas.
	FormatJSONC Format = "jsonc"
	// FormatTOML is TOML. Strings over more than one line are refused.
	FormatTOML Format = "toml"
	// FormatYAML is YAML in block style. The editor sets scalar keys of one
	// top-level block mapping and refuses every other form.
	FormatYAML Format = "yaml"
)

// API names the gateway route that the test of a tool calls.
type API string

// The routes that a test can call.
const (
	APIAnthropicMessages API = "anthropic-messages"
	APIOpenAIResponses   API = "openai-responses"
	APIOpenAIChat        API = "openai-chat"
)

// MaskedKey stands for the API key in a preview. The apply writes the real
// key in its place.
const MaskedKey = "spork_********"

// SnippetKey stands for the API key in a snippet.
const SnippetKey = "<your Spork API key>"

// SnippetModel stands for the model in a snippet while no model is loaded.
const SnippetModel = "<model>"

// Settings are the values that an integration writes.
type Settings struct {
	// Origin is the gateway address with scheme and port and no path, such
	// as http://127.0.0.1:7775. An OpenAI client adds /v1.
	Origin string
	// Key is the API key, MaskedKey in a preview, or SnippetKey in a
	// snippet.
	Key string
	// Model is the served name of the model.
	Model string
	// ContextLength is the context length of the model in tokens, or 0 when
	// it is not known.
	ContextLength int
}

// Edit sets one value in a settings file.
type Edit struct {
	// Table is the TOML table of the key, such as "model_providers.spork",
	// or "" for the top level. JSON edits leave it empty.
	Table string
	// Path is the key. For JSON it is the path from the top object, such as
	// ["env", "ANTHROPIC_BASE_URL"]. For TOML it has one element. For YAML it
	// has two elements: the top-level key and the key inside it.
	Path []string
	// Value is the value as JSON or TOML text. JSONString and TOMLString
	// make a string.
	Value string
}

// Target is what a test sends, as read back from the file.
type Target struct {
	// Origin is the gateway address without /v1.
	Origin string
	// Model is the model name.
	Model string
	// Key is the key in the file, or "" when the tool reads its key from the
	// environment.
	Key string
}

// Tool describes one integration. The tool packages hold the facts;
// registry.go turns them into a Tool.
type Tool struct {
	// ID is stable, in lower case with dashes, such as "claude-code".
	ID string
	// Title names the tool for people. The API key of the tool has this
	// name.
	Title string
	// DocsURL is the documentation page that the integration follows.
	DocsURL string
	// Checked is the date on which the integration was checked against
	// DocsURL, as YYYY-MM-DD.
	Checked string
	// Program is the program name that detect looks for on the search path,
	// or "".
	Program string
	// Dir is a folder under the home folder whose presence shows the tool,
	// as plain names.
	Dir []string
	// File is the settings file under the home folder, as plain names.
	File []string
	// Format is the format of File.
	Format Format
	// Manual returns why Spork must leave the file to the user, or "". It
	// reads the home folder and the environment of the daemon. Nil means
	// never.
	Manual func(home string, getenv func(string) string) string
	// Edits returns the changes for the settings, in order.
	Edits func(s Settings) []Edit
	// KeyInFile says that Edits writes Settings.Key into the file. Apply
	// then creates an API key named Title. Such a tool needs a LaunchEnv and
	// no LaunchNeedsFile: New refuses it otherwise.
	KeyInFile bool
	// KeyVar names the environment variable from which the tool reads its
	// key when KeyInFile is false.
	KeyVar string
	// Note is one sentence that the preview shows, or "".
	Note string
	// TestAPI is the route that Test calls.
	TestAPI API
	// TestTarget reads the target of a test from the file as Spork wrote
	// it.
	TestTarget func(doc []byte) (Target, error)
	// LaunchEnv returns the variables that "spork launch" sets for one
	// start of the tool, key included. Nil means the tool has no launch.
	LaunchEnv func(s Settings) [][2]string
	// LaunchNeedsFile says that the tool reads the gateway address and the
	// model from its file, so "spork launch" needs the file as Spork wrote
	// it and sets only the key.
	LaunchNeedsFile bool
	// LaunchArgs returns the arguments that "spork launch" puts before the
	// arguments of the user, or nil. They never hold the key: a command
	// line is visible to other programs.
	LaunchArgs func(s Settings) []string
}

// ReadFile reads the settings file of the tool under home. It refuses a
// link, as Apply does. A file that does not exist gives exists false and
// no error.
func (t Tool) ReadFile(home string) (doc []byte, exists bool, err error) {
	path, exists, err := resolve(home, t.File)
	if err != nil || !exists {
		return nil, exists, err
	}
	doc, err = readLimited(path)
	if err != nil {
		return nil, true, err
	}
	return doc, true, nil
}

// JSONString returns s as a JSON string. It does not escape <, > and &.
func JSONString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // A string always encodes.
	return strings.TrimSuffix(buf.String(), "\n")
}

// TOMLString returns s as a TOML basic string.
func TOMLString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// formatName names a format for people.
func formatName(f Format) string {
	switch f {
	case FormatJSON:
		return "JSON"
	case FormatJSONC:
		return "JSON with comments"
	case FormatTOML:
		return "TOML"
	case FormatYAML:
		return "YAML"
	}
	return string(f)
}

// applyEdits checks that doc is a document that the editors can change, makes
// the edits in order, and checks the result. Each edit first runs alone on doc,
// so that a refusal names a line of the file as the person has it, and not a
// line that an earlier edit added (D1662).
func applyEdits(f Format, doc []byte, edits []Edit) ([]byte, error) {
	if err := checkFormat(f, doc); err != nil {
		return nil, err
	}
	for _, e := range edits {
		if _, err := applyEdit(f, doc, e); err != nil {
			return nil, err
		}
	}
	out := doc
	for _, e := range edits {
		var err error
		if out, err = applyEdit(f, out, e); err != nil {
			return nil, err
		}
	}
	if err := checkFormat(f, out); err != nil {
		return nil, fmt.Errorf("the changed file is not valid %s: %w", formatName(f), err)
	}
	return out, nil
}

// applyEdit makes one edit of doc.
func applyEdit(f Format, doc []byte, e Edit) ([]byte, error) {
	switch f {
	case FormatJSON, FormatJSONC:
		return setJSON(doc, e.Path, e.Value)
	case FormatTOML:
		if len(e.Path) != 1 {
			return nil, fmt.Errorf("a TOML edit needs one key, not %d", len(e.Path))
		}
		return setTOML(doc, e.Table, e.Path[0], e.Value)
	case FormatYAML:
		if len(e.Path) != 2 {
			return nil, fmt.Errorf("a YAML edit needs two keys, not %d", len(e.Path))
		}
		return setYAML(doc, e.Path, e.Value)
	}
	return nil, fmt.Errorf("the format %q is not known", f)
}

// checkFormat reports whether the editors can change doc. An empty file is
// fine.
func checkFormat(f Format, doc []byte) error {
	if len(bytes.TrimSpace(doc)) == 0 {
		return nil
	}
	switch f {
	case FormatJSON, FormatJSONC:
		root, err := parseJSONDoc(doc)
		if err != nil {
			return err
		}
		if !root.object {
			return errors.New("the file does not hold a JSON object")
		}
		if f == FormatJSON && !json.Valid(doc) {
			return errors.New("the file is not valid JSON")
		}
		return nil
	case FormatTOML:
		// setTOML refuses what it cannot change safely. A trial edit on a
		// copy runs the same checks.
		_, err := setTOML(doc, "", "spork_check", `""`)
		return err
	case FormatYAML:
		return checkYAMLFormat(doc)
	}
	return fmt.Errorf("the format %q is not known", f)
}
