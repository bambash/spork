package basaltpack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits on what the reader keeps of the meta section.
const (
	// maxSources limits the list of source files. The reader looks at that
	// many entries of the list and walks past the rest.
	maxSources = 1024
	// maxSourceBytes is the longest entry of the list that the reader
	// decodes.
	maxSourceBytes = 4096
	// maxNameBytes is the longest name of a pack.
	maxNameBytes = 1024
	// maxLicenseBytes is the longest name or text of a licence.
	maxLicenseBytes = 1 << 20

	templateKey = "tokenizer.chat_template"
	// lengthSuffix ends the GGUF key of a context length.
	lengthSuffix = ".context_length"
)

// parseMeta decodes the meta section. The section must be a JSON object. A
// known key with a value of another type is left out and is not an error,
// because the keys differ by model and by converter version. When a key is
// there twice, the last one counts.
//
// The section is not decoded as a whole: a small section can describe
// millions of values. The reader walks the text, decodes the few values
// that it keeps, and stops storing at the limits of each list.
//
// hasTemplate reports the key tokenizer.chat_template among the GGUF keys.
func parseMeta(raw []byte) (meta *Meta, hasTemplate bool, err error) {
	body := bytes.Trim(raw, "\x00 \t\r\n")
	if len(body) == 0 || body[0] != '{' {
		return nil, false, fmt.Errorf("%w: the meta section is not a JSON object", ErrCorrupt)
	}
	if !json.Valid(body) {
		return nil, false, fmt.Errorf("%w: the meta section is not JSON", ErrCorrupt)
	}

	meta = &Meta{Raw: body}
	var keys ggufKeys
	t := jsonText{b: body}
	t.enter('{')
	for t.more() {
		switch key := t.key(); {
		case keyIs(key, "name"):
			meta.Name, _ = decodeText(t.value(), maxNameBytes)
		case keyIs(key, "license"):
			meta.License = parseLicense(t.value())
		case keyIs(key, "sources"):
			meta.Sources = parseSources(&t)
		case keyIs(key, "gguf_kv"):
			keys = parseKV(&t)
		default:
			t.value()
		}
	}

	kv := keys.kv
	meta.KV, meta.KVCut = kv, keys.cut
	meta.Architecture, _ = kv.Text("general.architecture")
	meta.SourceName, _ = kv.Text("general.name")
	meta.ContextLength = contextLength(kv, meta.Architecture, keys.cutLength)
	meta.Sampling = Sampling{
		Temperature: optional(kv.Float("general.sampling.temp")),
		TopP:        optional(kv.Float("general.sampling.top_p")),
		TopK:        optional(kv.Int("general.sampling.top_k")),
		MinP:        optional(kv.Float("general.sampling.min_p")),
	}
	return meta, keys.hasTemplate, nil
}

// parseLicense reads the licence value: an object with a name and a text. A
// plain string is taken as the text when it has more than one line, and as
// the name otherwise.
func parseLicense(raw []byte) License {
	var license License
	switch t := (jsonText{b: raw}); {
	case t.enter('{'):
		for t.more() {
			switch key := t.key(); {
			case keyIs(key, "name"):
				license.Name, _ = decodeText(t.value(), maxLicenseBytes)
			case keyIs(key, "text"):
				license.Text, _ = decodeText(t.value(), maxLicenseBytes)
			default:
				t.value()
			}
		}
	default:
		s, _ := decodeText(raw, maxLicenseBytes)
		if strings.Contains(s, "\n") {
			license.Text = s
		} else {
			license.Name = s
		}
	}
	return license
}

// parseSources reads the list of source files at t. It decodes the first
// maxSources entries and walks past the rest, so a list of any length takes
// a bounded amount of memory.
func parseSources(t *jsonText) []Source {
	if !t.enter('[') {
		t.value()
		return nil
	}
	var sources []Source
	for seen := 0; t.more(); seen++ {
		entry := t.value()
		if seen >= maxSources || len(entry) > maxSourceBytes {
			continue
		}
		if src, ok := parseSource(entry); ok {
			sources = append(sources, src)
		}
	}
	return sources
}

// parseSource reads one entry of the list of source files. ok is false for
// an entry that is not an object and for one that says nothing.
func parseSource(raw []byte) (src Source, ok bool) {
	// The limit of an entry also limits its strings. A byte that is not
	// UTF-8 becomes three bytes.
	const limit = 3 * maxSourceBytes
	t := jsonText{b: raw}
	if !t.enter('{') {
		return Source{}, false
	}
	var size int64
	for t.more() {
		switch key := t.key(); {
		case keyIs(key, "path"):
			src.Path, _ = decodeText(t.value(), limit)
		case keyIs(key, "sha256"):
			src.SHA256, _ = decodeText(t.value(), limit)
		case keyIs(key, "fingerprint_sha256_first_last_64mib_and_size"):
			src.Fingerprint, _ = decodeText(t.value(), limit)
		case keyIs(key, "size"):
			n, _ := decodeNumber(t.value())
			size, _ = n.(int64)
		default:
			t.value()
		}
	}
	src.Bytes = max(0, size)
	return src, src != (Source{}) || size != 0
}

// ggufKeys is what the GGUF keys of a meta section say.
type ggufKeys struct {
	// kv holds the small scalar values, to the limits of Values.
	kv Values
	// cut is the number of values that kv does not hold because of a limit:
	// see Meta.KVCut.
	cut int
	// cutLength reports that a context length is among them: a value under
	// a key that ends in lengthSuffix.
	cutLength bool
	// hasTemplate reports a chat template that is not empty. A template is
	// too long to store as a rule, so only its presence counts.
	hasTemplate bool
}

// parseKV reads the GGUF keys at t. It stores the small scalar values, to the
// limits of Values, and walks past the others without decoding them.
func parseKV(t *jsonText) ggufKeys {
	if !t.enter('{') {
		t.value()
		return ggufKeys{}
	}
	k := ggufKeys{kv: make(Values)}
	for t.more() {
		key, raw := t.key(), t.value()
		template := keyIs(key, templateKey)
		if template {
			k.hasTemplate = len(raw) > 2 && raw[0] == '"'
		}
		name, ok, full := keyName(k.kv, key)
		stored := false
		if ok {
			var value any
			if value, stored = decodeScalar(raw); stored {
				k.kv[name] = value
			} else {
				// The last value of a key counts, also when it is not stored.
				delete(k.kv, name)
			}
		}
		// A string, a number or a bool that kv can have a key for, and does
		// not hold, is cut. The template has a report of its own.
		if (ok || full) && !stored && !template && isScalar(raw) {
			k.cut++
			k.cutLength = k.cutLength || keyEndsIn(key, lengthSuffix)
		}
	}
	return k
}

// isScalar reports whether the text of a JSON value is a string, a number or
// a bool.
func isScalar(raw []byte) bool {
	return len(raw) > 0 && raw[0] != 'n' && raw[0] != '{' && raw[0] != '['
}

// keyName returns the name that the text of a key stands for, when kv holds
// the key or has room for it. ok is false otherwise: the key is too long for
// a Values, or kv is full and does not hold the key. full reports the second
// case. The checks come before the name is made, so a pack with millions of
// keys does not make millions of strings.
func keyName(kv Values, key []byte) (name string, ok, full bool) {
	if len(key) < 2 {
		return "", false, false
	}
	plain := key[1 : len(key)-1]
	if bytes.IndexByte(plain, '\\') >= 0 || !utf8.Valid(plain) {
		// A key with an escape, or with bytes that are not UTF-8, is rare.
		// It is decoded to find its name.
		if name, ok = decodeText(key, maxKeyBytes); !ok {
			return "", false, false
		}
		if _, known := kv[name]; !known && len(kv) >= maxValues {
			return "", false, true
		}
		return name, true, false
	}
	if len(plain) > maxKeyBytes {
		return "", false, false
	}
	if _, known := kv[string(plain)]; !known && len(kv) >= maxValues {
		return "", false, true
	}
	return string(plain), true, false
}

// keyEndsIn reports whether the name that the text of a key stands for ends
// in suffix. A key can be written with escapes.
func keyEndsIn(key []byte, suffix string) bool {
	if bytes.IndexByte(key, '\\') < 0 {
		// The text of a key has a quote at each end.
		end := len(key) - 1
		return end > len(suffix) && string(key[end-len(suffix):end]) == suffix
	}
	name, ok := decodeText(key, maxKeyBytes)
	return ok && strings.HasSuffix(name, suffix)
}

// keyIs reports whether the text of a key stands for name. A key can be
// written with escapes.
func keyIs(key []byte, name string) bool {
	if len(key) == len(name)+2 && string(key[1:len(key)-1]) == name {
		return true
	}
	if bytes.IndexByte(key, '\\') < 0 {
		return false
	}
	decoded, ok := decodeText(key, len(name))
	return ok && decoded == name
}

// contextLength returns the context length among the GGUF keys: the key of
// the model's architecture, or the only key that ends in .context_length.
// With several such keys and none for the architecture, the answer is not
// known, and the function returns 0.
//
// cutLength reports that kv does not hold every context length of the pack.
// The only such key of kv can then be the wrong one, so only the key of the
// architecture counts.
func contextLength(kv Values, arch string, cutLength bool) int64 {
	if arch != "" {
		if n, ok := kv.Int(arch + lengthSuffix); ok && n > 0 {
			return n
		}
	}
	if cutLength {
		return 0
	}
	var found int64
	count := 0
	for key := range kv {
		if !strings.HasSuffix(key, lengthSuffix) {
			continue
		}
		if n, ok := kv.Int(key); ok && n > 0 {
			found = n
			count++
		}
	}
	if count == 1 {
		return found
	}
	return 0
}

// optional returns a pointer to v, or nil when the value is absent.
func optional[T any](v T, ok bool) *T {
	if !ok {
		return nil
	}
	return &v
}

// jsonText walks JSON text that json.Valid accepted. It finds where each
// value starts and ends, and it allocates nothing. On text that is not JSON
// it still ends: every step moves forward.
type jsonText struct {
	b []byte
	i int
}

// peek returns the next byte that is not white space, or 0 at the end.
func (t *jsonText) peek() byte {
	for t.i < len(t.b) {
		switch c := t.b[t.i]; c {
		case ' ', '\t', '\r', '\n':
			t.i++
		default:
			return c
		}
	}
	return 0
}

// enter moves into the object or the list that starts with open. It reports
// false, and does not move, when the next value is of another kind.
func (t *jsonText) enter(open byte) bool {
	if t.peek() != open {
		return false
	}
	t.i++
	return true
}

// more moves to the next member of the open object, or to the next element
// of the open list. It reports false at the end and moves past it.
func (t *jsonText) more() bool {
	switch t.peek() {
	case 0:
		return false
	case '}', ']':
		t.i++
		return false
	case ',':
		t.i++
	}
	return t.peek() != 0
}

// key returns the text of the key of the next member, with its quotes, and
// moves to the value of the member.
func (t *jsonText) key() []byte {
	key := t.value()
	if t.peek() == ':' {
		t.i++
	}
	return key
}

// value returns the text of the next value and moves past it. The text is
// empty only at the end.
func (t *jsonText) value() []byte {
	if t.peek() == 0 {
		return nil
	}
	start := t.i
	switch t.b[start] {
	case '"':
		t.i = stringEnd(t.b, start)
	case '{', '[':
		for depth := 0; t.i < len(t.b); {
			c := t.b[t.i]
			if c == '"' {
				t.i = stringEnd(t.b, t.i)
				continue
			}
			t.i++
			if c == '{' || c == '[' {
				depth++
			} else if c == '}' || c == ']' {
				if depth--; depth == 0 {
					break
				}
			}
		}
	default:
		// A number or a word. It ends before the next byte of the structure.
		for t.i++; t.i < len(t.b) && strings.IndexByte(",:]} \t\r\n", t.b[t.i]) < 0; {
			t.i++
		}
	}
	return t.b[start:t.i]
}

// stringEnd returns the offset after the string that starts at b[i].
func stringEnd(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(b)
}
