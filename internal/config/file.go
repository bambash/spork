package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/bambash/spork/internal/store"
)

// fileHeader starts every config file that Spork writes.
const fileHeader = `# Spork settings.
#
# This file holds the settings that differ from the defaults.
#   List every setting and its value:   spork config show
#   Change a setting:                   spork config set <key> <value>
#
# Spork writes the whole file again when a setting changes. It keeps the
# values. It does not keep comments or the order of the lines.
`

// fileMode is the mode of the config file. The file holds no secret, and
// nobody but the owner has a reason to read it.
const fileMode = 0o600

// The byte-order marks that Windows editors and shells put at the start of a
// text file.
const (
	markUTF8    = "\xEF\xBB\xBF"
	markUTF16LE = "\xFF\xFE"
	markUTF16BE = "\xFE\xFF"
)

// Load reads the config file at path. A file that does not exist gives the
// defaults and no error. A file sets only the keys it holds; every other
// setting keeps its default.
//
// The file is read strictly. A key that is not a setting and a value of the
// wrong type are errors that name the key and the line. Such an error is a
// Problem with the code CodeInvalidFile. A file that exists and cannot be
// read is a Problem with the code CodeFileUnreadable. Load does not judge
// the values; Validate does.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, unreadable(path, err)
	}
	cfg, err := decode(data)
	if err != nil {
		return Config{}, Problem{Code: CodeInvalidFile, Message: path + ": " + err.Error()}
	}
	return cfg, nil
}

// Save writes cfg to the config file at path in one step: a reader finds the
// old file or the new file, never a part of either. The folder of path must
// exist.
//
// The file starts with a comment that says what it is, and holds only the
// settings that differ from the defaults. A file with every setting would
// pin the defaults of this version for this user, and a later change of a
// default would never reach them.
//
// Save does not judge the values; call Validate first. Save takes the lock
// of the file, as Update does, so it never writes inside the read and the
// write of an Update. A caller that reads the file, changes it and writes it
// back uses Update instead, so no other writer comes between its read and
// its write. When Save fails, the file is as it was, and the error is a
// Problem with the code CodeFileUnwritable, or CodeFileBusy when another
// writer held the lock for more than 5 seconds.
func Save(path string, cfg Config) error {
	return systemLock().save(context.Background(), path, cfg)
}

// write writes cfg to path without the lock. The caller holds it.
func write(path string, cfg Config) error {
	data := encode(cfg)
	// Read the text back before it replaces the old file, so that Spork
	// never writes a config file that it cannot load.
	back, err := decode(data)
	if err != nil {
		return unwritable(path, "the settings cannot be written as TOML ("+strings.TrimSuffix(err.Error(), ".")+")", nil)
	}
	if !equal(back, cfg) {
		return unwritable(path, "the settings do not read back as they were written", nil)
	}
	if err := store.WriteFileAtomic(path, data, fileMode); err != nil {
		return unwritable(path, systemReason(err), err)
	}
	return nil
}

// unreadable is the error of Load for a file that exists and cannot be read.
func unreadable(path string, cause error) error {
	reason, next := systemReason(cause), ""
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		// The words of the system for this case differ from system to
		// system, and on Windows they do not name the cause.
		reason, next = "it is a folder, not a file", " Rename or move the folder."
	} else if errors.Is(cause, fs.ErrPermission) {
		next = " Check that your account can read the file."
	}
	return Problem{
		Code:    CodeFileUnreadable,
		Message: fmt.Sprintf("Spork cannot read the config file %s: %s.%s", path, reason, next),
	}.withCause(cause)
}

// unwritable is the error of Save. The cause is the error of the system, or
// nil when the fault is in the settings.
func unwritable(path, reason string, cause error) error {
	next := ""
	if errors.Is(cause, fs.ErrPermission) {
		next = " Check that the file is not read-only and that your account can write to its folder."
	}
	p := Problem{
		Code:    CodeFileUnwritable,
		Message: fmt.Sprintf("Spork cannot write the config file %s: %s. The file is as it was.%s", path, reason, next),
	}
	if cause == nil {
		return p
	}
	return p.withCause(cause)
}

// encode returns the text of the config file for cfg.
func encode(cfg Config) []byte {
	def := Default()
	defaults := settings(&def)
	var b strings.Builder
	b.WriteString(fileHeader)
	section := ""
	for i, s := range settings(&cfg) {
		if s.equal(defaults[i]) {
			continue
		}
		sectionName, name, _ := strings.Cut(s.key, ".")
		if sectionName != section {
			section = sectionName
			b.WriteString("\n[" + section + "]\n")
		}
		b.WriteString(name + " = " + s.toml() + "\n")
	}
	return []byte(b.String())
}

// decode reads the text of a config file on top of the defaults. Its error
// is a Problem with a message that names the line.
func decode(data []byte) (Config, error) {
	// Windows PowerShell 5.1 writes a redirected file as UTF-16. The TOML
	// reader would report its first byte as a bad character, which tells the
	// user nothing.
	if bytes.HasPrefix(data, []byte(markUTF16LE)) || bytes.HasPrefix(data, []byte(markUTF16BE)) {
		return Config{}, fileProblem("The file is UTF-16 text. Save it as UTF-8.")
	}
	// TOML does not allow the UTF-8 mark, but some Windows tools write it.
	data = bytes.TrimPrefix(data, []byte(markUTF8))

	cfg := Default()
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&cfg); err != nil {
		return Config{}, explain(data, err)
	}
	// A list that the file leaves out or sets to [] is the empty list, never
	// nil, so that JSON output shows [] for it.
	for _, s := range settings(&cfg) {
		if s.isList() && s.value.IsNil() {
			s.value.Set(reflect.ValueOf([]string{}))
		}
	}
	return cfg, nil
}

// equal reports whether two configs hold the same value for every setting.
func equal(a, b Config) bool {
	other := settings(&b)
	for i, s := range settings(&a) {
		if !s.equal(other[i]) {
			return false
		}
	}
	return true
}

func fileProblem(format string, args ...any) Problem {
	return Problem{Code: CodeInvalidFile, Message: fmt.Sprintf(format, args...)}
}

// explain turns an error of the TOML reader into a Problem that names the
// key and the line in the words of the settings, not of the Go types.
func explain(data []byte, err error) Problem {
	var missing *toml.StrictMissingError
	if errors.As(err, &missing) {
		parts := make([]string, 0, len(missing.Errors))
		for i := range missing.Errors {
			line, _ := missing.Errors[i].Position()
			key := strings.Join(missing.Errors[i].Key(), ".")
			part := fmt.Sprintf("%s on line %d is not a setting", quote(key), line)
			if near := nearKeys(key); len(near) > 0 {
				part += " (did you mean " + strings.Join(near, ", ") + "?)"
			}
			parts = append(parts, part)
		}
		return fileProblem("%s.", strings.Join(parts, "; "))
	}

	var derr *toml.DecodeError
	if !errors.As(err, &derr) {
		return fileProblem("%s.", strings.TrimPrefix(err.Error(), "toml: "))
	}
	line, _ := derr.Position()
	key := strings.Join(derr.Key(), ".")
	if want := wantedType(key); want != "" {
		if have, ok := typeInFile(data, derr.Key()); ok && have != want {
			return fileProblem("%s on line %d must be %s, and the file has %s.", key, line, want, have)
		}
	}
	reason := strings.TrimPrefix(derr.Error(), "toml: ")
	if strings.Contains(reason, "escape") {
		// The usual cause is a Windows path in double quotes.
		reason += ". In double quotes a backslash starts an escape: write a path in single quotes, or write each backslash twice"
	}
	return fileProblem("line %d: %s.", line, reason)
}

// wantedType names the TOML type that key takes, in the words of typeName.
// It returns nothing for a key that is neither a setting nor a section.
func wantedType(key string) string {
	var cfg Config
	all := settings(&cfg)
	for _, s := range all {
		if s.key == key {
			return s.wants()
		}
	}
	for _, s := range all {
		if section, _, _ := strings.Cut(s.key, "."); section == key {
			return "a table of settings"
		}
	}
	return ""
}

// typeInFile names the type of the value that the file gives to key. It
// reports false when the file cannot be read without the settings in mind,
// or does not hold the key.
func typeInFile(data []byte, key []string) (string, bool) {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return "", false
	}
	var value any = doc
	for _, part := range key {
		table, ok := value.(map[string]any)
		if !ok {
			return "", false
		}
		if value, ok = table[part]; !ok {
			return "", false
		}
	}
	return typeName(value), true
}

// typeName names the type of a value from the TOML reader. For the types
// that a setting can have, it uses the words of setting.wants.
func typeName(value any) string {
	switch v := value.(type) {
	case int64:
		return "a whole number"
	case bool:
		return "true or false"
	case string:
		return "a string in quotes"
	case float64:
		return "a number with a fraction"
	case map[string]any:
		return "a table of settings"
	case []any:
		stringCount, tableCount := 0, 0
		for _, entry := range v {
			switch entry.(type) {
			case string:
				stringCount++
			case map[string]any:
				tableCount++
			}
		}
		switch {
		case stringCount == len(v):
			return "a list of strings"
		case tableCount == len(v):
			// The file has [[name]] where [name] was meant.
			return "a list of tables"
		default:
			return "a list with values that are not strings"
		}
	default:
		return "a date or a time"
	}
}
