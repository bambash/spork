package vllm

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bambash/spork/internal/engine"
)

// configHeader is the first line of every config file.
const configHeader = "# Written by Spork for one start. Change the recipe, not this file.\n"

// renderConfig writes options as the config file that "vllm serve --config"
// reads: one flat YAML mapping of scalars, in key order, so one recipe gives
// the same bytes every time.
//
// The server reads the file with PyYAML's safe loader and turns each entry
// into arguments (FlexibleArgumentParser.load_config_file):
//
//   - a bool becomes the bare flag when it is true, and the negated flag or
//     nothing when it is false, which depends on the build;
//   - every other scalar becomes the flag and str(value) as one argument.
//
// So a text must stay a text: the writer quotes every text, and a text that
// looks like a number, a boolean or null is read back as that text. A key is
// quoted too, because YAML reads the bare keys "on", "off", "yes" and "no" as
// booleans.
//
// A text is written as a double-quoted scalar in printable ASCII, with an
// escape for every other character. Python opens the file with the encoding
// of the system, which on Windows is not UTF-8, so the file must read the
// same in every encoding that is a superset of ASCII.
//
// An empty mapping is written as "{}": the server fails on a file that holds
// no mapping, and a file that holds comments only holds none.
func renderConfig(values engine.Options) string {
	var b strings.Builder
	b.WriteString(configHeader)
	keys := values.Keys()
	if len(keys) == 0 {
		b.WriteString("{}\n")
		return b.String()
	}
	for _, key := range keys {
		b.WriteString(quoteYAML(key))
		b.WriteString(": ")
		b.WriteString(scalarYAML(values[key]))
		b.WriteByte('\n')
	}
	return b.String()
}

// scalarYAML writes one value.
func scalarYAML(v engine.Value) string {
	switch v.Kind() {
	case engine.KindBool, engine.KindInt, engine.KindFloat:
		// Value.String writes a number with no exponent. A float with a
		// fraction holds a dot, which YAML reads as a float.
		return v.String()
	case engine.KindString:
		text, _ := v.AsString()
		return quoteYAML(text)
	default:
		return `""`
	}
}

// quoteYAML writes text as a double-quoted YAML scalar in printable ASCII.
func quoteYAML(text string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		switch {
		case r == utf8.RuneError && size == 1:
			// Not UTF-8. The contract refuses such a text before it gets
			// here, so this is a guard and not a path.
			b.WriteString(`\uFFFD`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r >= ' ' && r < 0x7f:
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02X`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			fmt.Fprintf(&b, `\U%08X`, r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// checkNumbers refuses a number that the server's argument reader would read
// in a way that Spork did not mean.
//
// The reader (FlexibleArgumentParser.parse_args) takes every argument that
// starts with a dash and holds a dot for a dotted option of the form
// "--name.key value". A negative number with a fraction, such as -0.5, is
// such an argument: the reader would take the next argument as its value and
// drop it, and that next argument can be one of the managed ones.
func checkNumbers(options engine.Options) error {
	for _, key := range options.Keys() {
		v := options[key]
		if f, ok := v.AsFloat(); ok && v.Kind() == engine.KindFloat && f < 0 {
			return engine.NewError(engine.CodeOptionValueInvalid, key,
				"option %q must not be a negative number with a fraction: vLLM reads %s as an option of its own", key, strconv.FormatFloat(f, 'f', -1, 64))
		}
	}
	return nil
}
