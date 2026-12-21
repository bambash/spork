package engine

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
)

// SettingType is the type of a setting.
type SettingType string

// The types of a setting.
const (
	// TypeBool is a switch. An engine gets the bare flag when the switch is
	// on. When it is off, the engine gets the flag that Setting.Off names,
	// or nothing when the setting names none.
	TypeBool SettingType = "bool"
	// TypeInt is a whole number.
	TypeInt SettingType = "int"
	// TypeFloat is a number, whole or not.
	TypeFloat SettingType = "float"
	// TypeString is free text.
	TypeString SettingType = "string"
	// TypeChoice is one text out of Setting.Choices.
	TypeChoice SettingType = "choice"
	// TypeJSON is one JSON object within the bounds of Setting.JSON. The
	// value is data: it is checked when it is saved and when a start is
	// planned, and it reaches the engine in canonical form only.
	TypeJSON SettingType = "json"
	// TypePath is the absolute path of a folder. CheckPath checks the form
	// of its text. A later step checks it against the model folders.
	TypePath SettingType = "path"
)

// Group says where a form shows a setting.
type Group string

// The groups of a setting.
const (
	// GroupSimple holds the settings that most users change.
	GroupSimple Group = "simple"
	// GroupAdvanced holds the settings that stay one step away.
	GroupAdvanced Group = "advanced"
)

// Setting is one setting that an engine accepts. It is data: a form is built
// from it and a recipe is validated against it.
type Setting struct {
	// Key is the option name, as the engine spells it without the dashes
	// in front.
	Key string `json:"key"`
	// Type is the type of the value.
	Type SettingType `json:"type"`
	// Group is "simple" or "advanced".
	Group Group `json:"group"`
	// Help says what the setting does, in plain words.
	Help string `json:"help"`
	// Default is the value the engine uses when the recipe has none. It is
	// unset when the engine has no fixed default. A switch with no default
	// counts as off by default.
	Default Value `json:"default,omitzero"`
	// Off is the option name that turns a switch off, as the engine spells
	// it without the dashes in front: "no-mmap" for the switch "mmap". Only
	// a switch has one. It is an option that the build accepts, and no
	// managed key and no refused key.
	//
	// A switch that is on by default needs it. Without it Spork can write
	// nothing that turns the switch off, so the value false is refused.
	Off string `json:"off,omitempty"`
	// Min and Max limit a number. Both ends are allowed values.
	Min Opt[float64] `json:"min,omitzero"`
	Max Opt[float64] `json:"max,omitzero"`
	// Choices are the allowed values of a choice.
	Choices []string `json:"choices,omitempty"`
	// Unit is the unit of a number, for example "tokens" or "MiB".
	Unit string `json:"unit,omitempty"`
	// JSON bounds a json setting. It is nil for every other type.
	JSON *JSONSpec `json:"json,omitempty"`
}

// Schema is the list of settings that one build of an engine accepts.
type Schema struct {
	Settings []Setting `json:"settings"`
	// ContextKey is the key of the setting that sets the context length, or
	// empty when the build offers none.
	ContextKey string `json:"context_key,omitempty"`
	// ContextGrows says that the cache of the engine grows with the
	// conversation, so a context as long as the model's costs no memory at
	// the start. A start whose settings hold no context length then gets the
	// full context length of the model. It is false for an engine that holds
	// memory for the whole context at the start, and for an engine where
	// that is not known.
	ContextGrows bool `json:"context_grows,omitempty"`
}

// Lookup returns the setting with the key.
func (s Schema) Lookup(key string) (Setting, bool) {
	for _, st := range s.Settings {
		if st.Key == key {
			return st, true
		}
	}
	return Setting{}, false
}

// Keys returns the option names of the schema, in the order of the schema.
func (s Schema) Keys() []string {
	out := make([]string, len(s.Settings))
	for i, st := range s.Settings {
		out[i] = st.Key
	}
	return out
}

// Defaults returns the default of every setting that has one.
func (s Schema) Defaults() Options {
	out := make(Options)
	for _, st := range s.Settings {
		if !st.Default.IsZero() {
			out[st.Key] = st.Default
		}
	}
	return out
}

// Validate checks option values against the schema. Every key must be a
// setting and every value must fit its setting. It reports every problem.
func (s Schema) Validate(options Options) error {
	var found problems
	for _, key := range options.Keys() {
		st, ok := s.Lookup(key)
		if !ok {
			found.add(CodeOptionUnknown, NewError(CodeOptionUnknown, key, "option %q is not a setting of this engine", key))
			continue
		}
		found.add(CodeOptionValueInvalid, st.Check(options[key]))
	}
	return found.err()
}

// Check reports whether v fits the setting.
func (s Setting) Check(v Value) error {
	switch s.Type {
	case TypeBool:
		on, ok := v.AsBool()
		if !ok {
			return s.bad("must be true or false")
		}
		// Leaving the flag out would keep the engine's default, which is on.
		if def, _ := s.Default.AsBool(); !on && def && s.Off == "" {
			return s.bad("cannot be false: the engine has it on by default and has no option that turns it off")
		}
	case TypeInt:
		i, ok := v.AsInt()
		if !ok {
			return s.bad("must be a whole number")
		}
		return s.checkRange(float64(i))
	case TypeFloat:
		f, ok := v.AsFloat()
		if !ok {
			return s.bad("must be a number")
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return s.bad("must be a finite number")
		}
		return s.checkRange(f)
	case TypeString:
		if v.Kind() != KindString {
			return s.bad("must be text")
		}
	case TypeChoice:
		text, ok := v.AsString()
		if !ok || !slices.Contains(s.Choices, text) {
			return s.bad("must be one of: " + strings.Join(s.Choices, ", "))
		}
	case TypeJSON:
		text, ok := v.AsString()
		if !ok {
			return s.bad("must be text that holds one JSON object")
		}
		if s.JSON == nil {
			return s.bad("has no bounds for its JSON value")
		}
		if _, err := s.JSON.Canonical(text); err != nil {
			return s.wrapJSON(err)
		}
	case TypePath:
		text, ok := v.AsString()
		if !ok {
			return s.bad("must be text")
		}
		if err := CheckPath(text); err != nil {
			return NewError(CodeOptionPathRefused, s.Key, "option %q %s", s.Key, err)
		}
	default:
		return s.bad("has a type that Spork does not know")
	}
	return nil
}

func (s Setting) checkRange(f float64) error {
	if lo, ok := s.Min.Get(); ok && f < lo {
		return s.bad("must be at least " + s.withUnit(lo))
	}
	if hi, ok := s.Max.Get(); ok && f > hi {
		return s.bad("must be at most " + s.withUnit(hi))
	}
	return nil
}

func (s Setting) withUnit(f float64) string {
	text := strconv.FormatFloat(f, 'f', -1, 64)
	if s.Unit != "" {
		text += " " + s.Unit
	}
	return text
}

func (s Setting) bad(reason string) error {
	return NewError(CodeOptionValueInvalid, s.Key, "option %q %s", s.Key, reason)
}

// wrapJSON names the setting in an error of a JSON value. The code of the
// error stays, so a form and a client can tell a size from a key.
func (s Setting) wrapJSON(err error) error {
	var coded *Error
	if errors.As(err, &coded) {
		return NewError(coded.Code, s.Key, "option %q %s", s.Key, coded.Message)
	}
	return s.bad(err.Error())
}
