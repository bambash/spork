package config

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// setting is one field of a section of a Config, with its dotted key.
type setting struct {
	key   string
	value reflect.Value
}

// settings lists the settings of cfg in the order of the struct. That is the
// order of the config file and of every listing. The values can be set. A
// field that is a struct is a table of settings: its key adds the toml tag of
// each of its fields, as in engines.repos.basalt.repo.
func settings(cfg *Config) []setting {
	root := reflect.ValueOf(cfg).Elem()
	var out []setting
	for i := range root.NumField() {
		out = appendSettings(out, root.Type().Field(i).Tag.Get("toml"), root.Field(i))
	}
	return out
}

// appendSettings adds the fields of the struct v under the key prefix.
func appendSettings(out []setting, prefix string, v reflect.Value) []setting {
	for j := range v.NumField() {
		key := prefix + "." + v.Type().Field(j).Tag.Get("toml")
		if field := v.Field(j); field.Kind() == reflect.Struct {
			out = appendSettings(out, key, field)
			continue
		}
		out = append(out, setting{key: key, value: v.Field(j)})
	}
	return out
}

// find returns the setting of cfg with the given key.
func find(cfg *Config, key string) (setting, bool) {
	for _, s := range settings(cfg) {
		if s.key == key {
			return s, true
		}
	}
	return setting{}, false
}

// unsupported is the panic message for a field type that this file does not
// handle. Only a change to Config can cause it, and the tests of this
// package then fail at once.
func (s setting) unsupported() string {
	return fmt.Sprintf("config: the setting %s has the type %s; a setting is an int, a bool, a string, a []string or a struct of them", s.key, s.value.Type())
}

// isList reports whether the setting holds a list.
func (s setting) isList() bool {
	_, ok := s.value.Interface().([]string)
	return ok
}

// text returns the value as Get gives it.
func (s setting) text() string {
	switch v := s.value.Interface().(type) {
	case int:
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	case string:
		return v
	case []string:
		return strings.Join(v, "\n")
	}
	panic(s.unsupported())
}

// toml returns the value as the config file holds it.
func (s setting) toml() string {
	switch v := s.value.Interface().(type) {
	case int:
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	case string:
		return tomlString(v)
	case []string:
		quoted := make([]string, len(v))
		for i, entry := range v {
			quoted[i] = tomlString(entry)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	}
	panic(s.unsupported())
}

// typeName names the type of one value of the setting for a KeyInfo. A list
// has the type of its entries.
func (s setting) typeName() string {
	switch s.value.Interface().(type) {
	case int:
		return TypeInt
	case bool:
		return TypeBool
	case string, []string:
		return TypeString
	}
	panic(s.unsupported())
}

// wants names the type of the setting for a message.
func (s setting) wants() string {
	switch s.value.Interface().(type) {
	case int:
		return "a whole number"
	case bool:
		return "true or false"
	case string:
		return "a string in quotes"
	case []string:
		return "a list of strings"
	}
	panic(s.unsupported())
}

// equal reports whether two settings hold the same value. A list that is
// nil equals a list that is empty.
func (s setting) equal(other setting) bool {
	if list, ok := s.value.Interface().([]string); ok {
		otherList, _ := other.value.Interface().([]string)
		return slices.Equal(list, otherList)
	}
	return s.value.Interface() == other.value.Interface()
}

// parse reads text as a value of the setting's type and stores it.
func (s setting) parse(text string) error {
	switch s.value.Interface().(type) {
	case int:
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			return problemf(CodeInvalidValue, s.key, "%s takes a whole number, and %s is not one.", s.key, quote(text))
		}
		s.value.SetInt(int64(n))
	case bool:
		b, err := strconv.ParseBool(strings.TrimSpace(text))
		if err != nil {
			return problemf(CodeInvalidValue, s.key, "%s takes true or false, and %s is neither.", s.key, quote(text))
		}
		s.value.SetBool(b)
	case string:
		// The config file is UTF-8 and cannot hold other bytes.
		if !utf8.ValidString(text) {
			return problemf(CodeInvalidValue, s.key, "The value for %s is not valid UTF-8 text.", s.key)
		}
		s.value.SetString(text)
	case []string:
		if !utf8.ValidString(text) {
			return problemf(CodeInvalidValue, s.key, "The value for %s is not valid UTF-8 text.", s.key)
		}
		entries := []string{}
		for line := range strings.SplitSeq(text, "\n") {
			if line = strings.TrimSuffix(line, "\r"); line != "" {
				entries = append(entries, line)
			}
		}
		s.value.Set(reflect.ValueOf(entries))
	default:
		panic(s.unsupported())
	}
	return nil
}

func problemf(code, key, format string, args ...any) Problem {
	return Problem{Code: code, Key: key, Message: fmt.Sprintf(format, args...)}
}

// tomlString writes s as a TOML string. A value that holds a backslash or a
// double quote, such as a Windows path, goes in single quotes, where TOML
// reads every character as it is. That is the form a person can read and
// copy. A value that single quotes cannot hold gets double quotes and
// escapes.
func tomlString(s string) string {
	plain, literal := true, true
	for _, r := range s {
		switch {
		case r == '\\' || r == '"':
			plain = false
		case r == '\'':
			literal = false
		case r < 0x20 || r == 0x7f:
			plain, literal = false, false
		}
	}
	if plain {
		return `"` + s + `"`
	}
	if literal {
		return "'" + s + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Keys returns the key of every setting, in the order of the config file. A
// key is the name of the section and the name of the setting with a dot
// between them, such as gateway.port.
func Keys() []string {
	var cfg Config
	all := settings(&cfg)
	keys := make([]string, len(all))
	for i, s := range all {
		keys[i] = s.key
	}
	return keys
}

// IsList reports whether key names a setting that holds a list of values.
// Get and Set write a list as one entry on each line.
func IsList(key string) bool {
	var cfg Config
	s, ok := find(&cfg, key)
	return ok && s.isList()
}

// Get returns the value of key in cfg as text: a number in digits, a switch
// as true or false, a string as it is, and a list as one entry on each
// line. For a key that is not a setting, the error is a Problem with the
// code CodeUnknownKey that names the keys that are close.
func Get(cfg Config, key string) (string, error) {
	s, ok := find(&cfg, key)
	if !ok {
		return "", unknownKey(key)
	}
	return s.text(), nil
}

// Set reads value as the type of key and stores it in cfg. It takes the
// forms that Get gives. A switch also takes the other forms of
// strconv.ParseBool. For a list, each line of value is one entry, empty
// lines are passed over, and an empty value gives the empty list.
//
// Set checks the type only; Validate judges the value. The error is a
// Problem: CodeUnknownKey for a key that is not a setting, with the keys
// that are close, and CodeInvalidValue for text that the type cannot hold.
// After an error cfg is as it was.
func Set(cfg *Config, key, value string) error {
	s, ok := find(cfg, key)
	if !ok {
		return unknownKey(key)
	}
	return s.parse(value)
}

func unknownKey(key string) Problem {
	msg := "There is no setting named " + quote(key) + "."
	if hint := didYouMean(key); hint != "" {
		msg += " " + hint
	} else {
		msg += " The settings are: " + strings.Join(Keys(), ", ") + "."
	}
	return Problem{Code: CodeUnknownKey, Key: key, Message: msg}
}

// didYouMean returns a question that names the settings close to key, or
// nothing when no setting is close.
func didYouMean(key string) string {
	switch near := nearKeys(key); len(near) {
	case 0:
		return ""
	case 1:
		return "Did you mean " + near[0] + "?"
	default:
		return "Did you mean one of these: " + strings.Join(near, ", ") + "?"
	}
}

// nearKeys returns the settings that key is most likely meant to be. It
// takes the first of three groups that is not empty:
//
//  1. The keys that are one typing slip away, or the key itself in other
//     letter case. That is strong evidence, so nothing else is added.
//  2. The keys that are two slips away, and the keys with one half right:
//     the section, with a name that starts the same way, or the name, in
//     another section. A name or a section alone counts as a half.
//  3. The keys of the section, when at least the section exists.
func nearKeys(key string) []string {
	want := strings.ToLower(key)
	section, name, dotted := strings.Cut(want, ".")
	keys := Keys()

	var near []string
	closest := 1
	for _, k := range keys {
		d := editDistance(want, k)
		if d > closest {
			continue
		}
		if d < closest {
			closest, near = d, nil
		}
		near = append(near, k)
	}
	if len(near) > 0 {
		return near
	}

	for _, k := range keys {
		ksection, kname, _ := strings.Cut(k, ".")
		var half bool
		switch {
		case !dotted:
			half = slip(want, ksection) || slip(want, kname)
		case section == ksection:
			half = strings.HasPrefix(kname, name) || strings.HasPrefix(name, kname)
		default:
			half = name == kname
		}
		if half || slip(want, k) {
			near = append(near, k)
		}
	}
	if len(near) > 0 {
		return near
	}

	for _, k := range keys {
		if ksection, _, _ := strings.Cut(k, "."); dotted && section == ksection {
			near = append(near, k)
		}
	}
	return near
}

// slip reports whether a is b with at most two typing slips. A short word
// gets fewer slips, or every short word would match.
func slip(a, b string) bool {
	d := editDistance(a, b)
	return d <= 2 && d*3 <= max(len(a), len(b))
}

// editDistance counts the edits that turn a into b. An edit adds, removes
// or replaces one character, or swaps two neighbours.
func editDistance(a, b string) int {
	beforeLast := make([]int, len(b)+1)
	last := make([]int, len(b)+1)
	row := make([]int, len(b)+1)
	for j := range last {
		last[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row[0] = i
		for j := 1; j <= len(b); j++ {
			replace := last[j-1]
			if a[i-1] != b[j-1] {
				replace++
			}
			row[j] = min(last[j]+1, row[j-1]+1, replace)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], beforeLast[j-2]+1)
			}
		}
		beforeLast, last, row = last, row, beforeLast
	}
	return last[len(b)]
}
