package gateway

import (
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
	// modelFrom and modelTo are the bytes of the body that hold the last
	// top-level model text, its quotes included: from is the opening quote
	// and to is after the closing one. They are set when named is true.
	modelFrom, modelTo int64
}

const (
	// maxRawKey is the longest key that the scan keeps, with its quotes. A
	// key that decodes to "model" or "stream" is shorter.
	maxRawKey = 64
	// maxRawModel is the longest model text that the scan keeps, with its
	// quotes. A longer text is not kept, so a large body costs no copy.
	maxRawModel = 4 << 10
)

// longModel stands for a model text longer than maxRawModel. No loaded model
// has such a name, so the gateway refuses it as an unknown name, as it does
// the whole text.
const longModel = "\x00model text longer than the scan keeps"

// scanner reads the bytes of a body across its chunks. It copies none of
// them, except into the two buffers below, which it reuses for every key and
// every model field. So its memory does not grow with the number of keys.
type scanner struct {
	// chunks are the chunks after chunk.
	chunks [][]byte
	chunk  []byte
	at     int
	// base is the number of bytes of the chunks before chunk, so base + at is
	// the offset of the next byte in the body.
	base int64

	// key holds the raw text of the last top-level key. scratch holds the
	// raw text of a nested key, which is never read.
	key     []byte
	scratch []byte
	// model holds the raw text of the last model field, when it is whole.
	modelRaw []byte
	// modelWhole says that the last model field fits in model.
	modelWhole bool
}

// load moves to the next chunk that has a byte. It returns false at the end
// of the body.
func (s *scanner) load() bool {
	for s.at >= len(s.chunk) {
		if len(s.chunks) == 0 {
			return false
		}
		s.base += int64(len(s.chunk))
		s.chunk, s.chunks, s.at = s.chunks[0], s.chunks[1:], 0
	}
	return true
}

// offset returns the offset in the body of the next byte.
func (s *scanner) offset() int64 { return s.base + int64(s.at) }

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
			break
		}
		if !isSpace(c) {
			return bodyFacts{}, errNotJSONObject
		}
	}
	// Every model field was checked to be a text. Only the last one is
	// decoded, once.
	if f.named {
		f.model = longModel
		if s.modelWhole {
			name, err := decodedText(s.modelRaw)
			if err != nil {
				return bodyFacts{}, err
			}
			f.model = name
		}
	}
	return f, nil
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
		raw, keep := &s.scratch, 0
		if top != nil {
			raw, keep = &s.key, maxRawKey
		}
		whole, err := s.text(raw, keep)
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
		case top != nil && whole && keyIs(s.key, "model"):
			err = s.model(c, depth, top)
		case top != nil && whole && keyIs(s.key, "stream"):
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
		// The opening quote is read already, so it is the byte before the
		// next one.
		from := s.offset() - 1
		whole, err := s.text(&s.modelRaw, maxRawModel)
		if err != nil {
			return err
		}
		top.named = true
		top.modelFrom, top.modelTo = from, s.offset()
		s.modelWhole = whole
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
		_, err := s.text(&s.scratch, 0)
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
// encoding/json does. When the raw text with both quotes fits in keep, it is
// written into dst, which is reused, and whole is true. With keep 0 it keeps
// nothing and allocates nothing.
func (s *scanner) text(dst *[]byte, keep int) (bool, error) {
	raw := (*dst)[:0]
	if keep > 0 && cap(raw) < keep {
		raw = make([]byte, 0, keep)
	}
	t := textBuf{raw: raw, keep: keep}
	t.add('"')
	err := s.readText(&t)
	whole := err == nil && t.n <= t.keep
	if whole {
		*dst = t.raw
	} else {
		*dst = t.raw[:0]
	}
	return whole, err
}

// readText reads the rest of a string and checks each byte of it.
func (s *scanner) readText(t *textBuf) error {
	for {
		c, ok := s.next()
		if !ok {
			return errNotJSONObject
		}
		switch {
		case c == '"':
			t.add(c)
			return nil
		case c < 0x20:
			return errNotJSONObject
		case c == '\\':
			t.add(c)
			e, ok := s.next()
			if !ok {
				return errNotJSONObject
			}
			t.add(e)
			switch e {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for range 4 {
					h, ok := s.next()
					if !ok || !isHex(h) {
						return errNotJSONObject
					}
					t.add(h)
				}
			default:
				return errNotJSONObject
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

// keyIs reports whether the raw text of a key, with its quotes, decodes to
// name, which is ASCII. It builds no decoded text: a byte or an escape that is
// not ASCII cannot match, and a control escape never matches a name.
func keyIs(raw []byte, name string) bool {
	body := raw[1 : len(raw)-1]
	n := 0
	for j := 0; j < len(body); {
		var c byte
		switch {
		case body[j] != '\\':
			c = body[j]
			j++
		case body[j+1] == 'u':
			v := hexValue(body[j+2 : j+6])
			j += 6
			if v >= 0x80 {
				return false
			}
			c = byte(v)
		default:
			c = simpleEscape(body[j+1])
			j += 2
		}
		if c >= 0x80 || n >= len(name) || name[n] != c {
			return false
		}
		n++
	}
	return n == len(name)
}

// simpleEscape returns the byte of an escape that is one character, or 0 for
// a control character, which no name holds.
func simpleEscape(e byte) byte {
	switch e {
	case '"', '\\', '/':
		return e
	}
	return 0
}

// hexValue returns the value of four hex digits, which the scan checked.
func hexValue(h []byte) uint32 {
	var v uint32
	for _, c := range h {
		switch {
		case isDigit(c):
			v = v<<4 | uint32(c-'0')
		default:
			v = v<<4 | uint32((c|0x20)-'a'+10)
		}
	}
	return v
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
