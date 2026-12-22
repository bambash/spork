package gateway

import (
	"bytes"
	"encoding/json"
)

// bodyFacts is what the gateway reads of a request body.
type bodyFacts struct {
	// model is the text of the last top-level "model" field. It is longModel
	// when that text is longer than maxRawModel.
	model string
	// named says that the body has a top-level "model" field with a text.
	named bool
	// stream says that the last top-level "stream" field is the literal true.
	stream bool
}

const (
	// maxRawKey is the longest key that the scan decodes, with its quotes. A
	// key that decodes to "model" or "stream" is shorter.
	maxRawKey = 64
	// maxRawModel is the longest model text that the scan keeps, with its
	// quotes. A longer text is not copied, so a large body costs no copy.
	maxRawModel = 4 << 10
)

// longModel stands for a model text longer than maxRawModel. No loaded model
// has such a name, so the gateway refuses it as an unknown name, as it does
// the whole text.
const longModel = "\x00model text longer than the scan keeps"

// scanner reads the bytes of a body across its chunks. It copies none of
// them.
type scanner struct {
	// chunks are the chunks after chunk.
	chunks [][]byte
	chunk  []byte
	at     int
}

// load moves to the next chunk that has a byte. It returns false at the end
// of the body.
func (s *scanner) load() bool {
	for s.at >= len(s.chunk) {
		if len(s.chunks) == 0 {
			return false
		}
		s.chunk, s.chunks, s.at = s.chunks[0], s.chunks[1:], 0
	}
	return true
}

// next returns the next byte of the body.
func (s *scanner) next() (byte, bool) {
	if !s.load() {
		return 0, false
	}
	c := s.chunk[s.at]
	s.at++
	return c, true
}

// peek returns the next byte of the body without taking it.
func (s *scanner) peek() (byte, bool) {
	if !s.load() {
		return 0, false
	}
	return s.chunk[s.at], true
}

// token skips the white space and returns the next byte.
func (s *scanner) token() (byte, error) {
	for {
		c, ok := s.next()
		if !ok {
			return 0, errNotJSONObject
		}
		if !isSpace(c) {
			return c, nil
		}
	}
}

// scanBody reads the top-level "model" and "stream" fields of a JSON object
// that the chunks hold. It accepts and refuses what findModel and wantsStream
// accept and refuse: the whole body must be one valid object, and the scan
// is as strict as encoding/json. It returns the facts of an accepted body,
// and an error with empty facts for any other body.
func scanBody(chunks [][]byte) (bodyFacts, error) {
	s := &scanner{chunks: chunks}
	c, err := s.token()
	if err != nil {
		return bodyFacts{}, err
	}
	if c != '{' {
		return bodyFacts{}, errNotJSONObject
	}
	var f bodyFacts
	if err := s.object(1, &f); err != nil {
		return bodyFacts{}, err
	}
	for {
		c, ok := s.next()
		if !ok {
			return f, nil
		}
		if !isSpace(c) {
			return bodyFacts{}, errNotJSONObject
		}
	}
}

// object reads the members of an object whose opening brace is read already.
// top is the facts of the top-level object, and nil for a nested one. The
// depth is the depth of this object, the top-level object being 1.
func (s *scanner) object(depth int, top *bodyFacts) error {
	c, err := s.token()
	if err != nil {
		return err
	}
	if c == '}' {
		return nil
	}
	for {
		if c != '"' {
			return errNotJSONObject
		}
		keep := 0
		if top != nil {
			keep = maxRawKey
		}
		raw, whole, err := s.text(keep)
		if err != nil {
			return err
		}
		if c, err = s.token(); err != nil {
			return err
		}
		if c != ':' {
			return errNotJSONObject
		}
		if c, err = s.token(); err != nil {
			return err
		}
		switch {
		case top != nil && whole && decodedIs(raw, "model"):
			err = s.model(c, depth, top)
		case top != nil && whole && decodedIs(raw, "stream"):
			// Only the literal true starts with a t, so a value that is
			// valid and starts with t is true.
			err = s.value(c, depth)
			top.stream = c == 't'
		default:
			err = s.value(c, depth)
		}
		if err != nil {
			return err
		}
		if c, err = s.token(); err != nil {
			return err
		}
		switch c {
		case '}':
			return nil
		case ',':
			if c, err = s.token(); err != nil {
				return err
			}
		default:
			return errNotJSONObject
		}
	}
}

// model reads the value of a top-level "model" field, whose first byte is
// read already. A value that is not a text makes the body refused, as the
// decoder of findModel does: a delimiter at once, and a literal only when it
// is valid.
func (s *scanner) model(c byte, depth int, top *bodyFacts) error {
	switch c {
	case '"':
		raw, whole, err := s.text(maxRawModel)
		if err != nil {
			return err
		}
		top.named = true
		top.model = longModel
		if whole {
			name, err := decodedText(raw)
			if err != nil {
				return err
			}
			top.model = name
		}
		return nil
	case '{', '[':
		return errModelNotText
	}
	if err := s.value(c, depth); err != nil {
		return err
	}
	return errModelNotText
}

// value reads a value whose first byte is read already. The depth is the
// depth of the object or array that holds the value.
func (s *scanner) value(c byte, depth int) error {
	switch {
	case c == '{' || c == '[':
		if depth+1 > maxDepth {
			return errTooDeep
		}
		return s.container(c, depth+1)
	case c == '"':
		_, _, err := s.text(0)
		return err
	case c == '-' || isDigit(c):
		return s.number(c)
	case c == 't':
		return s.word("true")
	case c == 'f':
		return s.word("false")
	case c == 'n':
		return s.word("null")
	}
	return errNotJSONObject
}

// container reads an object or an array whose opening byte is read already.
func (s *scanner) container(open byte, depth int) error {
	if open == '{' {
		return s.object(depth, nil)
	}
	return s.array(depth)
}

// array reads the values of an array whose opening bracket is read already.
func (s *scanner) array(depth int) error {
	c, err := s.token()
	if err != nil {
		return err
	}
	if c == ']' {
		return nil
	}
	for {
		if err := s.value(c, depth); err != nil {
			return err
		}
		if c, err = s.token(); err != nil {
			return err
		}
		switch c {
		case ']':
			return nil
		case ',':
			if c, err = s.token(); err != nil {
				return err
			}
		default:
			return errNotJSONObject
		}
	}
}

// textBuf keeps the raw bytes of a text while they fit in keep, and counts all
// of them.
type textBuf struct {
	raw     []byte
	n, keep int
}

func (t *textBuf) add(c byte) {
	t.n++
	if t.n <= t.keep {
		t.raw = append(t.raw, c)
	}
}

// text reads a string whose opening quote is read already, and checks it as
// encoding/json does. It returns the raw bytes with both quotes when they fit
// in keep, and whole is then true. With keep 0 it keeps nothing and copies
// nothing.
func (s *scanner) text(keep int) ([]byte, bool, error) {
	t := textBuf{keep: keep}
	if keep > 0 {
		// One allocation for the kept bytes: growing the buffer would copy it
		// several times.
		t.raw = make([]byte, 0, keep)
	}
	t.add('"')
	for {
		c, ok := s.next()
		if !ok {
			return nil, false, errNotJSONObject
		}
		switch {
		case c == '"':
			t.add(c)
			if t.n > t.keep {
				return nil, false, nil
			}
			return t.raw, true, nil
		case c < 0x20:
			return nil, false, errNotJSONObject
		case c == '\\':
			t.add(c)
			e, ok := s.next()
			if !ok {
				return nil, false, errNotJSONObject
			}
			t.add(e)
			switch e {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for range 4 {
					h, ok := s.next()
					if !ok || !isHex(h) {
						return nil, false, errNotJSONObject
					}
					t.add(h)
				}
			default:
				return nil, false, errNotJSONObject
			}
		default:
			t.add(c)
		}
	}
}

// number reads the rest of a number whose first byte is read already. The
// byte after the number is left in the body.
func (s *scanner) number(c byte) error {
	if c == '-' {
		d, ok := s.next()
		if !ok || !isDigit(d) {
			return errNotJSONObject
		}
		c = d
	}
	if c != '0' {
		s.digits()
	}
	if p, ok := s.peek(); ok && p == '.' {
		s.next()
		if !s.digit() {
			return errNotJSONObject
		}
		s.digits()
	}
	if p, ok := s.peek(); ok && (p == 'e' || p == 'E') {
		s.next()
		if p, ok := s.peek(); ok && (p == '+' || p == '-') {
			s.next()
		}
		if !s.digit() {
			return errNotJSONObject
		}
		s.digits()
	}
	return nil
}

// digits skips the digits that follow.
func (s *scanner) digits() {
	for {
		p, ok := s.peek()
		if !ok || !isDigit(p) {
			return
		}
		s.next()
	}
}

// digit reads one byte that must be a digit.
func (s *scanner) digit() bool {
	d, ok := s.next()
	return ok && isDigit(d)
}

// word reads the rest of the literal lit, whose first byte is read already.
func (s *scanner) word(lit string) error {
	for i := 1; i < len(lit); i++ {
		c, ok := s.next()
		if !ok || c != lit[i] {
			return errNotJSONObject
		}
	}
	return nil
}

// decodedIs reports whether the raw text of a string, with its quotes, decodes
// to name. A text without an escape is compared in place, without a copy.
func decodedIs(raw []byte, name string) bool {
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1:len(raw)-1]) == name
	}
	text, err := decodedText(raw)
	return err == nil && text == name
}

// decodedText returns the text of a raw string that the scan has checked.
func decodedText(raw []byte) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", errNotJSONObject
	}
	return text, nil
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
