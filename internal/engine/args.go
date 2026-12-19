package engine

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on what a recipe can hold.
const (
	// MaxKeyLen is the longest option name, in bytes.
	MaxKeyLen = 64
	// MaxValueLen is the longest text value, in bytes. The whole command
	// line of a Windows process is limited to 32,767 characters.
	MaxValueLen = 8192
)

// OptionRules are the limits that CheckOptions applies to the options of a
// recipe.
type OptionRules struct {
	// Managed are the option names that Spork sets itself.
	Managed []string
	// Refused are the option names that no recipe may set.
	Refused []string
	// Allowed are the option names that the build accepts. An option that
	// is not in the list is refused, so a shortened or misspelled name
	// cannot reach the engine and pass as a managed or refused option there.
	Allowed []string
	// Schema holds the type and the limits of the options it knows. An
	// allowed option that the schema does not know is checked as a plain
	// scalar only, and cannot be false: only the schema knows how an engine
	// turns a switch off.
	Schema Schema
}

// CheckKey reports whether an option name is a plain name: lower-case
// letters, digits and single dashes, starting with a letter. A plain name
// cannot be read as two arguments, as a short flag, or as a second spelling
// of a managed name.
func CheckKey(key string) error {
	if !isPlainKey(key) {
		return NewError(CodeOptionKeyInvalid, key,
			"option name %s is not a plain name: use lower-case letters, digits and single dashes, and start with a letter", shown(key))
	}
	return nil
}

func isPlainKey(key string) bool {
	if key == "" || len(key) > MaxKeyLen {
		return false
	}
	if key[0] < 'a' || key[0] > 'z' {
		return false
	}
	for i := 1; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-':
			if key[i-1] == '-' || i == len(key)-1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// CheckOptions checks the options of a recipe against the rules that hold
// for every engine: a plain name, a plain scalar value, no managed key, no
// refused key, only options that the build accepts, and no "false" that
// Spork cannot write. A switch is not set together with the option that
// turns it off. It reports every problem, in key order.
func CheckOptions(options Options, rules OptionRules) error {
	var found problems
	for _, key := range options.Keys() {
		found.add(CodeOptionValueInvalid, checkOption(key, options[key], rules))
		// The two options say one thing twice. With both, the command line
		// would hold both flags, and the engine would choose between them.
		if st, ok := rules.Schema.Lookup(key); ok && st.Type == TypeBool && st.Off != "" {
			if _, both := options[st.Off]; both {
				found.add(CodeOptionValueInvalid, NewError(CodeOptionValueInvalid, key,
					"option %q and option %q set the same switch: keep one of the two", key, st.Off))
			}
		}
	}
	return found.err()
}

func checkOption(key string, v Value, rules OptionRules) error {
	if err := CheckKey(key); err != nil {
		return err
	}
	switch {
	case slices.Contains(rules.Managed, key):
		return NewError(CodeOptionManaged, key, "option %q is set by Spork and cannot be changed in a recipe", key)
	case slices.Contains(rules.Refused, key):
		return NewError(CodeOptionRefused, key, "option %q is not allowed in a recipe", key)
	case !slices.Contains(rules.Allowed, key):
		return NewError(CodeOptionUnknown, key, "option %q is not an option of this engine build", key)
	}
	if err := checkValue(key, v); err != nil {
		return err
	}
	if st, ok := rules.Schema.Lookup(key); ok {
		return st.Check(v)
	}
	// An option that is not a setting is written as the engine's own flag.
	// There is no flag to write for "false", and leaving the option out is
	// right only when the engine has it off by default, which Spork cannot
	// know here.
	if on, ok := v.AsBool(); ok && !on {
		return NewError(CodeOptionValueInvalid, key,
			"option %q cannot be false: Spork does not know how the engine turns it off. Leave it out, or set the option of the engine that turns it off", key)
	}
	return nil
}

// checkValue checks that a value is a plain scalar that is safe as one
// argument.
func checkValue(key string, v Value) error {
	bad := func(reason string) error {
		return NewError(CodeOptionValueInvalid, key, "option %q %s", key, reason)
	}
	switch v.Kind() {
	case KindBool, KindInt:
		return nil
	case KindFloat:
		if f, _ := v.AsFloat(); math.IsNaN(f) || math.IsInf(f, 0) {
			return bad("must be a finite number")
		}
		return nil
	case KindString:
		text, _ := v.AsString()
		if len(text) > MaxValueLen {
			return bad("is too long")
		}
		if reason := unsafeText(text); reason != "" {
			return bad(reason)
		}
		// An engine that reads its arguments with a common parser takes a
		// value that starts with a dash for the next option.
		if strings.HasPrefix(text, "-") {
			return bad("must not start with a dash")
		}
		return nil
	default:
		return bad("has no value")
	}
}

// unsafeText returns the reason why text cannot be shown and passed on as it
// is, or an empty string when it can. Control characters break a log line
// and an argument. Format characters, such as the ones that reverse the
// reading direction, make a shown command line differ from the real one.
func unsafeText(text string) string {
	if !utf8.ValidString(text) {
		return "is not valid UTF-8 text"
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return "holds a control character"
		}
	}
	return ""
}

// shown returns text in quotes for an error message, cut to a length that
// keeps the message readable.
func shown(text string) string {
	const limit = 40
	if utf8.RuneCountInString(text) > limit {
		text = string([]rune(text)[:limit]) + "..."
	}
	return strconv.Quote(text)
}

// OptionArgs turns options into arguments, in key order, so the same recipe
// always gives the same command line. A switch that is on becomes its bare
// flag. A switch that is off becomes the flag that its setting names in
// Setting.Off. It is left out when the setting names none, which is right
// because the engine then has the switch off by default. Every other value
// becomes the flag and one argument.
//
// The options must have passed CheckRequest or CheckOptions with the same
// schema. That check refuses a "false" that cannot be written, and a switch
// that is set together with the option that turns it off.
func OptionArgs(options Options, schema Schema) []string {
	var args []string
	for _, key := range options.Keys() {
		v := options[key]
		if on, ok := v.AsBool(); ok {
			st, _ := schema.Lookup(key)
			switch {
			case on:
				args = append(args, "--"+key)
			case st.Off != "":
				args = append(args, "--"+st.Off)
			}
			continue
		}
		if v.IsZero() {
			continue
		}
		args = append(args, "--"+key, v.String())
	}
	return args
}

// Args builds the argument list of a plan: the head that the adapter fixes,
// the options in key order as OptionArgs writes them, then the managed
// arguments. Set LaunchPlan.ManagedArgs to len(managed).
//
// The managed arguments come last, so an option cannot override the listener
// or the key in an engine that takes the last occurrence of a flag. In an
// engine that takes the first occurrence, only ManagedKeys and RefusedKeys
// keep such an option out.
func Args(head []string, options Options, schema Schema, managed []string) []string {
	return slices.Concat(head, OptionArgs(options, schema), managed)
}
