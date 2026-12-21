package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The ceilings of a JSON setting. A spec states its own limits, and it
// cannot state a limit above these.
const (
	// maxJSONBytes is the size of the text of one value, before it is made
	// canonical.
	maxJSONBytes = 4096
	// maxJSONDepth counts the objects that a value nests, the top object
	// included. A list holds only scalars and adds no depth.
	maxJSONDepth = 4
	// maxJSONKeys is the count of keys in one object.
	maxJSONKeys = 64
	// maxJSONList is the count of items in one list.
	maxJSONList = 256
	// maxJSONText is the size of one text, a key included, in bytes.
	maxJSONText = 256
	// maxJSONWhole is the largest whole number that a float64 holds exactly.
	maxJSONWhole = 1 << 53
)

// JSONType is the type of one field of a closed JSON object.
type JSONType string

// The types of a JSON field.
const (
	// JSONBool is a switch.
	JSONBool JSONType = "bool"
	// JSONInt is a whole number.
	JSONInt JSONType = "int"
	// JSONFloat is a number, whole or not.
	JSONFloat JSONType = "float"
	// JSONString is text. It holds no control character, no address, no
	// backslash and no leading slash.
	JSONString JSONType = "string"
	// JSONChoice is one text out of JSONField.Choices.
	JSONChoice JSONType = "choice"
	// JSONPath is the absolute path of a folder, checked by CheckPath.
	JSONPath JSONType = "path"
	// JSONIntList is a list of whole numbers.
	JSONIntList JSONType = "int_list"
)

// JSONSpec states the bounds of a json setting. A value must be one JSON
// object. Its size, depth and key count stay within the limits, and its keys
// and values match either the closed fields or the open keys.
type JSONSpec struct {
	// MaxBytes is the size of the text, before it is made canonical.
	MaxBytes int `json:"max_bytes"`
	// MaxDepth is the number of nested objects. 1 means a flat object.
	MaxDepth int `json:"max_depth"`
	// MaxKeys is the count of keys in one object.
	MaxKeys int `json:"max_keys"`
	// Fields are the only keys of a closed object. A key that is not in
	// Fields is refused. Set either Fields or Open, not both.
	Fields []JSONField `json:"fields,omitempty"`
	// Open allows any key that fits, at any depth, except the denied keys.
	// It is nil for a closed object.
	Open *OpenKeys `json:"open,omitempty"`
}

// JSONField is one key of a closed object.
type JSONField struct {
	// Key is the key, as the JSON text spells it.
	Key string `json:"key"`
	// Type is the type of the value.
	Type JSONType `json:"type"`
	// Min and Max limit a number, or each item of an int_list. Both ends
	// are allowed values.
	Min Opt[float64] `json:"min,omitzero"`
	Max Opt[float64] `json:"max,omitzero"`
	// Choices are the allowed values of a choice.
	Choices []string `json:"choices,omitempty"`
	// MaxLen limits the bytes of a text or the items of a list. Zero means
	// that the list has the ceiling of the package, and that a text has its
	// ceiling only. It must be from 1 to 256 for an int_list.
	MaxLen int `json:"max_len,omitempty"`
	// Pattern is a regular expression that the whole text must match. It is
	// for a string field only. A pattern that does not compile fails
	// JSONSpec.Validate.
	Pattern string `json:"pattern,omitempty"`
}

// OpenKeys allows any key that fits KeyPattern. A denied key is refused at
// any depth.
type OpenKeys struct {
	// KeyPattern is a regular expression that every key must match, for
	// example ^[A-Za-z_][A-Za-z0-9_]{0,63}$.
	KeyPattern string `json:"key_pattern"`
	// Denied are the keys that no object may hold.
	Denied []string `json:"denied,omitempty"`
	// Scalars says that every value is a scalar: true or false, a number or
	// text. A nested object or a list is then refused.
	Scalars bool `json:"scalars,omitempty"`
	// ValuePattern is a regular expression that every text value of the
	// object must match in full, at any depth and in any list. It is empty
	// for no rule. A pattern that does not compile fails Validate.
	ValuePattern string `json:"value_pattern,omitempty"`
	// ValueNoDoubleDot refuses a text value that holds two dots in a row, at
	// any depth. A pattern cannot say that, so the rule has its own flag.
	ValueNoDoubleDot bool `json:"value_no_double_dot,omitempty"`
}

// Validate reports whether the spec states bounds that Canonical can use.
// A spec that fails is a defect of the engine, not of a user's value.
func (s JSONSpec) Validate() error {
	switch {
	case s.MaxBytes < 1 || s.MaxBytes > maxJSONBytes:
		return fmt.Errorf("json spec: max bytes must be from 1 to %d", maxJSONBytes)
	case s.MaxDepth < 1 || s.MaxDepth > maxJSONDepth:
		return fmt.Errorf("json spec: max depth must be from 1 to %d", maxJSONDepth)
	case s.MaxKeys < 1 || s.MaxKeys > maxJSONKeys:
		return fmt.Errorf("json spec: max keys must be from 1 to %d", maxJSONKeys)
	case (len(s.Fields) == 0) == (s.Open == nil):
		return errors.New("json spec: name either the fields of a closed object or the open keys, not both")
	case s.Open != nil:
		return s.Open.validate()
	}
	seen := make(map[string]bool, len(s.Fields))
	for _, f := range s.Fields {
		if !plainName(f.Key) {
			return fmt.Errorf("json spec: field key %q is not a plain name", f.Key)
		}
		if seen[f.Key] {
			return fmt.Errorf("json spec: field key %q is named twice", f.Key)
		}
		seen[f.Key] = true
		if err := f.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (f JSONField) validate() error {
	if f.Pattern != "" {
		if f.Type != JSONString {
			return fmt.Errorf("json spec: field %q has a pattern and is not a text", f.Key)
		}
		if _, err := compileWhole(f.Pattern); err != nil {
			return fmt.Errorf("json spec: field %q has a pattern that does not compile: %w", f.Key, err)
		}
	}
	number := f.Type == JSONInt || f.Type == JSONFloat || f.Type == JSONIntList
	if !number && (f.Min.IsKnown() || f.Max.IsKnown()) {
		return fmt.Errorf("json spec: field %q has a limit and is not a number", f.Key)
	}
	lo, hasLo := f.Min.Get()
	hi, hasHi := f.Max.Get()
	if hasLo && hasHi && lo > hi {
		return fmt.Errorf("json spec: field %q has a lower limit above its upper limit", f.Key)
	}
	if f.Type == JSONChoice && len(f.Choices) == 0 {
		return fmt.Errorf("json spec: field %q is a choice with no choices", f.Key)
	}
	if f.Type != JSONChoice && len(f.Choices) > 0 {
		return fmt.Errorf("json spec: field %q has choices and is not a choice", f.Key)
	}
	switch f.Type {
	case JSONBool, JSONInt, JSONFloat, JSONChoice, JSONPath:
		if f.MaxLen != 0 {
			return fmt.Errorf("json spec: field %q has a length and is not a text or a list", f.Key)
		}
	case JSONString:
		if f.MaxLen < 0 || f.MaxLen > maxJSONText {
			return fmt.Errorf("json spec: field %q has a text length from 0 to %d", f.Key, maxJSONText)
		}
	case JSONIntList:
		if f.MaxLen < 1 || f.MaxLen > maxJSONList {
			return fmt.Errorf("json spec: field %q has a list length from 1 to %d", f.Key, maxJSONList)
		}
	default:
		return fmt.Errorf("json spec: field %q has the unknown type %q", f.Key, f.Type)
	}
	return nil
}

func (o OpenKeys) validate() error {
	if o.KeyPattern == "" {
		return errors.New("json spec: the open keys have no key pattern")
	}
	if _, err := regexp.Compile(o.KeyPattern); err != nil {
		return fmt.Errorf("json spec: the key pattern does not compile: %w", err)
	}
	if o.ValuePattern != "" {
		if _, err := compileWhole(o.ValuePattern); err != nil {
			return fmt.Errorf("json spec: the value pattern does not compile: %w", err)
		}
	}
	for _, key := range o.Denied {
		if !plainName(key) {
			return fmt.Errorf("json spec: denied key %q is not a plain name", key)
		}
	}
	return nil
}

// Canonical checks text against the spec. It returns the canonical form of
// the value: compact JSON with the keys sorted and one spelling per number.
// Two equal values give the same text, so a saved value does not change when
// it is saved again.
//
// The errors carry a code. Their key is the key of the value that fails, and
// their message is a phrase that Setting.Check places after the setting name.
func (s JSONSpec) Canonical(text string) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	obj, err := s.read(text)
	if err != nil {
		return "", err
	}
	if err := s.check(obj); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return "", fmt.Errorf("write the canonical JSON: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// read parses text into a tree of maps, lists, bools, strings, int64 and
// float64. It checks the size before it parses, and it stops at the first
// object that nests too deep, so a hostile value costs little.
func (s JSONSpec) read(text string) (map[string]any, error) {
	if len(text) > s.MaxBytes {
		return nil, NewError(CodeOptionJSONTooLarge, "", "is larger than %d bytes", s.MaxBytes)
	}
	if !utf8.ValidString(text) {
		return nil, NewError(CodeOptionJSONInvalid, "", "is not valid UTF-8 text")
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, NewError(CodeOptionJSONInvalid, "", "is not valid JSON")
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, NewError(CodeOptionJSONInvalid, "", "must be one JSON object")
	}
	obj, err := s.readObject(dec, 1)
	if err != nil {
		return nil, err
	}
	// A second value, or any text after the object, is refused. The decoder
	// returns io.EOF only when the input ends.
	if _, err := dec.Token(); err != io.EOF {
		return nil, NewError(CodeOptionJSONInvalid, "", "has data after the JSON object")
	}
	return obj, nil
}

// readObject reads the keys of an object whose opening brace is read. Its
// depth is the number of objects that enclose it, itself included.
func (s JSONSpec) readObject(dec *json.Decoder, depth int) (map[string]any, error) {
	if depth > s.MaxDepth {
		return nil, NewError(CodeOptionJSONTooLarge, "", "nests deeper than %d levels", s.MaxDepth)
	}
	obj := make(map[string]any)
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, NewError(CodeOptionJSONInvalid, "", "is not valid JSON")
		}
		if d, ok := tok.(json.Delim); ok && d == '}' {
			return obj, nil
		}
		key, ok := tok.(string)
		if !ok {
			return nil, NewError(CodeOptionJSONInvalid, "", "is not valid JSON")
		}
		if len(key) > maxJSONText {
			return nil, NewError(CodeOptionJSONTooLarge, key, "has a key longer than %d bytes", maxJSONText)
		}
		if _, dup := obj[key]; dup {
			return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q twice", key)
		}
		if len(obj) == s.MaxKeys {
			return nil, NewError(CodeOptionJSONTooLarge, "", "has more than %d keys in one object", s.MaxKeys)
		}
		val, err := s.readValue(dec, key, depth)
		if err != nil {
			return nil, err
		}
		obj[key] = val
	}
}

// readValue reads one value of the key. Only an object nests, so the
// recursion stops at the depth limit of readObject.
func (s JSONSpec) readValue(dec *json.Decoder, key string, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, NewError(CodeOptionJSONInvalid, key, "is not valid JSON")
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return s.readObject(dec, depth+1)
		case '[':
			return readList(dec, key)
		}
	case string:
		return textValue(key, t)
	case bool:
		return t, nil
	case json.Number:
		return jsonNumber(key, t)
	case nil:
		return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a null value", key)
	}
	return nil, NewError(CodeOptionJSONInvalid, key, "is not valid JSON")
}

// readList reads the items of a list whose opening bracket is read. An item
// is a scalar, so a list adds no depth and no recursion.
func readList(dec *json.Decoder, key string) ([]any, error) {
	out := []any{}
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, NewError(CodeOptionJSONInvalid, key, "is not valid JSON")
		}
		if d, ok := tok.(json.Delim); ok && d == ']' {
			return out, nil
		}
		if len(out) == maxJSONList {
			return nil, NewError(CodeOptionJSONTooLarge, key, "has a list longer than %d items", maxJSONList)
		}
		switch t := tok.(type) {
		case string:
			v, err := textValue(key, t)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		case bool:
			out = append(out, t)
		case json.Number:
			v, err := jsonNumber(key, t)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		default:
			return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a list that holds only numbers, text, true or false", key)
		}
	}
}

func textValue(key, text string) (string, error) {
	if len(text) > maxJSONText {
		return "", NewError(CodeOptionJSONTooLarge, key, "has the key %q with a text longer than %d bytes", key, maxJSONText)
	}
	return text, nil
}

// jsonNumber turns a number literal into int64 when it is whole and holds
// exactly in a float64, and into float64 otherwise. One number has one
// form, so 1, 1.0 and 1e0 give the same text.
func jsonNumber(key string, lit json.Number) (any, error) {
	text := lit.String()
	if !strings.ContainsAny(text, ".eE") {
		// A whole literal is read exactly, so that a digit beyond 2^53 is
		// refused and not rounded to a neighbour.
		i, err := strconv.ParseInt(text, 10, 64)
		if err != nil || i > maxJSONWhole || i < -maxJSONWhole {
			return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a whole number above 2^53", key)
		}
		return i, nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a number that is not finite", key)
	}
	// Every float above 2^53 is whole. The encoder would write it as a long
	// whole literal, which the whole-number branch refuses on the next read.
	// So it is refused here, on the first read.
	if math.Abs(f) > maxJSONWhole {
		return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a number above 2^53 in size", key)
	}
	// A literal with a non-zero digit that reads as zero is too small to keep.
	if f == 0 && hasNonZeroDigit(text) {
		return nil, NewError(CodeOptionJSONInvalid, key, "has the key %q with a number too small to keep", key)
	}
	if f == math.Trunc(f) {
		return int64(f), nil
	}
	return f, nil
}

// hasNonZeroDigit reports whether the mantissa of a number literal has a digit
// other than zero. It ignores the exponent.
func hasNonZeroDigit(lit string) bool {
	mantissa, _, _ := strings.Cut(strings.ToLower(lit), "e")
	return strings.Trim(mantissa, "-+0.") != ""
}

// check reports whether the tree of an object fits the spec.
func (s JSONSpec) check(obj map[string]any) error {
	if s.Open != nil {
		return s.Open.check(obj)
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		f, ok := s.field(key)
		if !ok {
			return NewError(CodeOptionJSONKeyRefused, key, "has the key %q, which is not allowed", key)
		}
		if err := f.check(obj[key]); err != nil {
			return err
		}
	}
	return nil
}

func (s JSONSpec) field(key string) (JSONField, bool) {
	for _, f := range s.Fields {
		if f.Key == key {
			return f, true
		}
	}
	return JSONField{}, false
}

func (f JSONField) check(v any) error {
	switch f.Type {
	case JSONBool:
		if _, ok := v.(bool); !ok {
			return jsonWrong(f.Key, "must be true or false")
		}
	case JSONInt:
		i, ok := v.(int64)
		if !ok {
			return jsonWrong(f.Key, "must be a whole number")
		}
		return f.checkRange(float64(i))
	case JSONFloat:
		x, ok := jsonFloat(v)
		if !ok {
			return jsonWrong(f.Key, "must be a number")
		}
		return f.checkRange(x)
	case JSONString, JSONChoice:
		text, ok := v.(string)
		if !ok {
			return jsonWrong(f.Key, "must be text")
		}
		if err := checkJSONText(f.Key, text); err != nil {
			return err
		}
		if f.MaxLen > 0 && len(text) > f.MaxLen {
			return NewError(CodeOptionJSONTooLarge, f.Key, "has the key %q with a text longer than %d bytes", f.Key, f.MaxLen)
		}
		if f.Type == JSONChoice && !slices.Contains(f.Choices, text) {
			return jsonWrong(f.Key, "must be one of: "+strings.Join(f.Choices, ", "))
		}
		if f.Pattern != "" {
			re, err := compileWhole(f.Pattern)
			if err != nil {
				return fmt.Errorf("json field %q has a pattern that does not compile: %w", f.Key, err)
			}
			if !re.MatchString(text) {
				return jsonWrong(f.Key, "has a text that does not match the allowed form")
			}
		}
	case JSONPath:
		text, ok := v.(string)
		if !ok {
			return jsonWrong(f.Key, "must be text")
		}
		if err := CheckPath(text); err != nil {
			return NewError(CodeOptionPathRefused, f.Key, "has the key %q with a path that %s", f.Key, err)
		}
	case JSONIntList:
		list, ok := v.([]any)
		if !ok {
			return jsonWrong(f.Key, "must be a list of whole numbers")
		}
		if f.MaxLen > 0 && len(list) > f.MaxLen {
			return NewError(CodeOptionJSONTooLarge, f.Key, "has the key %q with a list longer than %d items", f.Key, f.MaxLen)
		}
		for _, item := range list {
			i, ok := item.(int64)
			if !ok {
				return jsonWrong(f.Key, "must be a list of whole numbers")
			}
			if err := f.checkRange(float64(i)); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("json field %q has the unknown type %q", f.Key, f.Type)
	}
	return nil
}

func (f JSONField) checkRange(x float64) error {
	lo, hasLo := f.Min.Get()
	hi, hasHi := f.Max.Get()
	switch {
	case hasLo && hasHi:
		if x < lo || x > hi {
			return jsonWrong(f.Key, fmt.Sprintf("must be from %s to %s", fmtBound(lo), fmtBound(hi)))
		}
	case hasLo:
		if x < lo {
			return jsonWrong(f.Key, "must be at least "+fmtBound(lo))
		}
	case hasHi:
		if x > hi {
			return jsonWrong(f.Key, "must be at most "+fmtBound(hi))
		}
	}
	return nil
}

// check reports whether the tree of an object fits the open keys. It
// recurses only as deep as the walk allowed, so the recursion is bounded.
func (o OpenKeys) check(obj map[string]any) error {
	re, err := regexp.Compile(o.KeyPattern)
	if err != nil {
		return fmt.Errorf("json spec: the key pattern does not compile: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !re.MatchString(key) || slices.Contains(o.Denied, key) {
			return NewError(CodeOptionJSONKeyRefused, key, "has the key %q, which is not allowed", key)
		}
		if err := o.checkValue(key, obj[key]); err != nil {
			return err
		}
	}
	return nil
}

func (o OpenKeys) checkValue(key string, v any) error {
	switch x := v.(type) {
	case map[string]any:
		if o.Scalars {
			return jsonWrong(key, "must be true or false, a number, or text")
		}
		return o.check(x)
	case []any:
		if o.Scalars {
			return jsonWrong(key, "must be true or false, a number, or text")
		}
		for _, item := range x {
			if err := o.checkValue(key, item); err != nil {
				return err
			}
		}
	case string:
		if err := checkJSONText(key, x); err != nil {
			return err
		}
		return o.checkText(key, x)
	}
	return nil
}

// checkText applies the text rules of an open object to one text value.
func (o OpenKeys) checkText(key, text string) error {
	if o.ValueNoDoubleDot && strings.Contains(text, "..") {
		return jsonWrong(key, "is text that holds two dots in a row")
	}
	if o.ValuePattern == "" {
		return nil
	}
	re, err := compileWhole(o.ValuePattern)
	if err != nil {
		return fmt.Errorf("json spec: the value pattern does not compile: %w", err)
	}
	if !re.MatchString(text) {
		return jsonWrong(key, "is text that does not match the allowed form")
	}
	return nil
}

// checkJSONText refuses a text that could name a file, an address or an
// option in disguise. A path field checks its text with CheckPath instead.
func checkJSONText(key, text string) error {
	if reason := unsafeText(text); reason != "" {
		return jsonWrong(key, "is text that "+reason)
	}
	switch {
	case strings.Contains(text, "://"):
		return jsonWrong(key, "is text that holds an address")
	case strings.Contains(text, `\`):
		return jsonWrong(key, "is text that holds a backslash")
	case strings.HasPrefix(text, "/"):
		return jsonWrong(key, "is text that starts with a slash")
	}
	return nil
}

// compileWhole compiles a pattern that must match the whole text. The pattern
// alone must compile, so that its own parts cannot close the group around it.
func compileWhole(pattern string) (*regexp.Regexp, error) {
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, err
	}
	return regexp.Compile("^(?:" + pattern + ")$")
}

func jsonWrong(key, reason string) error {
	return NewError(CodeOptionJSONInvalid, key, "has the key %q with a value that %s", key, reason)
}

func jsonFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func fmtBound(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// plainName reports whether s is a key of letters, digits, dashes and
// underscores.
func plainName(s string) bool {
	if s == "" || len(s) > maxJSONText {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}
