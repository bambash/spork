package checkpoint

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"unicode/utf8"
)

// Limits of the JSON reader.
const (
	// maxDepth is how deep objects and arrays can nest. No file of a
	// checkpoint nests more than a few levels.
	maxDepth = 64
	// maxKeyBytes is the longest key that the reader hands to its caller. A
	// longer key is walked past and matches no name.
	maxKeyBytes = 512
	// maxNumberBytes is the longest number that the reader hands to its
	// caller.
	maxNumberBytes = 64
)

// errTooDeep reports JSON text that nests deeper than maxDepth.
var errTooDeep = fmt.Errorf("%w: the JSON text nests more than %d deep", ErrCorrupt, maxDepth)

// lexer reads JSON text forward and checks its syntax. The caller walks the
// structure: it says which value it expects next, and the lexer hands that
// value over or walks past it.
//
// The lexer holds one short token at a time and never the whole text, so the
// memory that it takes does not depend on the size of the text. encoding/json
// cannot give that: its decoder holds a whole token, and a token can be as
// long as the file.
type lexer struct {
	r     *bufio.Reader
	pos   int64 // bytes of the text that were consumed
	depth int   // open objects and arrays
	// first[d] is true while the object or array at depth d has no member.
	first [maxDepth + 1]bool
	// buf holds the token that was last handed over.
	buf []byte
}

func newLexer(r io.Reader) *lexer {
	// The buffer for tokens is never nil, so an empty key is not nil. A nil
	// key marks a key that is too long.
	return &lexer{r: bufio.NewReaderSize(r, 64<<10), buf: make([]byte, 0, 64)}
}

// errorf returns a syntax error at the current position.
func (l *lexer) errorf(format string, args ...any) error {
	return fmt.Errorf("%w: JSON text, byte %d: %s", ErrCorrupt, l.pos, fmt.Sprintf(format, args...))
}

// read returns the next byte. The end of the text is a syntax error here:
// the caller is inside a value.
func (l *lexer) read() (byte, error) {
	c, err := l.r.ReadByte()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return 0, l.errorf("the text ends early")
		}
		return 0, err
	}
	l.pos++
	return c, nil
}

// unread puts back the byte that read returned last.
func (l *lexer) unread() {
	// UnreadByte fails only when no byte was read before it.
	if err := l.r.UnreadByte(); err == nil {
		l.pos--
	}
}

// peek returns the next byte that is not white space, and leaves it unread.
func (l *lexer) peek() (byte, error) {
	for {
		c, err := l.read()
		if err != nil {
			return 0, err
		}
		if !isSpace(c) {
			l.unread()
			return c, nil
		}
	}
}

// expect reads the next byte that is not white space, which must be want.
func (l *lexer) expect(want byte) error {
	c, err := l.peek()
	if err != nil {
		return err
	}
	if c != want {
		return l.errorf("found %q, want %q", c, want)
	}
	_, err = l.read()
	return err
}

// end checks that only white space follows.
func (l *lexer) end() error {
	for {
		c, err := l.r.ReadByte()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !isSpace(c) {
			return l.errorf("found %q after the end of the value", c)
		}
		l.pos++
	}
}

// enter reads the start of an object ('{') or of an array ('['). The caller
// then calls member or element until that reports the end.
func (l *lexer) enter(open byte) error {
	if err := l.expect(open); err != nil {
		return err
	}
	if l.depth == maxDepth {
		return errTooDeep
	}
	l.depth++
	l.first[l.depth] = true
	return nil
}

// member moves to the next member of the open object. It returns the key, and
// the caller must then read the value. more is false when the object ends.
//
// The key is valid until the next call of a method of the lexer. A key of
// more than maxKeyBytes is returned as nil.
func (l *lexer) member() (key []byte, more bool, err error) {
	return l.nextMember(maxKeyBytes)
}

// nextMember is member with a limit on the key that is handed over.
func (l *lexer) nextMember(limit int) (key []byte, more bool, err error) {
	c, err := l.peek()
	if err != nil {
		return nil, false, err
	}
	if c == '}' {
		_, err = l.read()
		l.depth--
		return nil, false, err
	}
	if !l.first[l.depth] {
		if c != ',' {
			return nil, false, l.errorf("found %q, want ',' or '}'", c)
		}
		if _, err := l.read(); err != nil {
			return nil, false, err
		}
		if c, err = l.peek(); err != nil {
			return nil, false, err
		}
	}
	l.first[l.depth] = false
	if c != '"' {
		return nil, false, l.errorf("found %q, want a key", c)
	}
	key, ok, err := l.str(limit)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		key = nil
	}
	if err := l.expect(':'); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// element moves to the next element of the open array. The caller must then
// read the element. more is false when the array ends.
func (l *lexer) element() (more bool, err error) {
	c, err := l.peek()
	if err != nil {
		return false, err
	}
	if c == ']' {
		_, err = l.read()
		l.depth--
		return false, err
	}
	if !l.first[l.depth] {
		if c != ',' {
			return false, l.errorf("found %q, want ',' or ']'", c)
		}
		if _, err := l.read(); err != nil {
			return false, err
		}
	}
	l.first[l.depth] = false
	return true, nil
}

// skip reads one value of any kind and checks its syntax.
func (l *lexer) skip() error {
	c, err := l.peek()
	if err != nil {
		return err
	}
	switch {
	case c == '{':
		if err := l.enter('{'); err != nil {
			return err
		}
		for {
			_, more, err := l.nextMember(0)
			if err != nil || !more {
				return err
			}
			if err := l.skip(); err != nil {
				return err
			}
		}
	case c == '[':
		if err := l.enter('['); err != nil {
			return err
		}
		for {
			more, err := l.element()
			if err != nil || !more {
				return err
			}
			if err := l.skip(); err != nil {
				return err
			}
		}
	case c == '"':
		_, _, err := l.str(0)
		return err
	case c == '-' || isDigit(c):
		_, _, err := l.num(0)
		return err
	case c == 't':
		return l.literal("true")
	case c == 'f':
		return l.literal("false")
	case c == 'n':
		return l.literal("null")
	}
	return l.errorf("found %q, want a value", c)
}

// literal reads the given word.
func (l *lexer) literal(word string) error {
	for i := range len(word) {
		c, err := l.read()
		if err != nil {
			return err
		}
		if c != word[i] {
			return l.errorf("found %q in the word %s", c, word)
		}
	}
	return nil
}

// str reads a string. It returns the string when its text in the file has at
// most limit bytes. A longer string is read to its end and ok is false.
//
// The result is the string as encoding/json decodes it: the escapes are
// resolved, and a byte that is not UTF-8 becomes the replacement character.
// It is valid until the next call of a method of the lexer.
func (l *lexer) str(limit int) (val []byte, ok bool, err error) {
	if err := l.expect('"'); err != nil {
		return nil, false, err
	}
	l.buf = l.buf[:0]
	fits, escaped := true, false
	// keep adds bytes of the text to the token while the token fits.
	keep := func(text ...byte) {
		if fits && len(l.buf)+len(text) <= limit {
			l.buf = append(l.buf, text...)
		} else {
			fits = false
		}
	}
	for {
		c, err := l.read()
		if err != nil {
			return nil, false, err
		}
		switch {
		case c == '"':
			if !fits {
				return nil, false, nil
			}
			if escaped || !utf8.Valid(l.buf) {
				if err := l.decode(); err != nil {
					return nil, false, err
				}
			}
			return l.buf, true, nil
		case c < 0x20:
			return nil, false, l.errorf("a control character in a string")
		case c != '\\':
			keep(c)
			continue
		}
		escaped = true
		e, err := l.read()
		if err != nil {
			return nil, false, err
		}
		switch e {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			keep(c, e)
		case 'u':
			var hex [4]byte
			for i := range hex {
				if hex[i], err = l.read(); err != nil {
					return nil, false, err
				}
				if !isHex(hex[i]) {
					return nil, false, l.errorf("found %q in a \\u escape", hex[i])
				}
			}
			keep(c, e, hex[0], hex[1], hex[2], hex[3])
		default:
			return nil, false, l.errorf("the escape \\%c is not known", e)
		}
	}
}

// decode replaces the text of a string in buf with the string that it stands
// for. The string is at most three times as long as its text: a byte that is
// not UTF-8 becomes the replacement character, which takes three bytes.
func (l *lexer) decode() error {
	quoted := make([]byte, 0, len(l.buf)+2)
	quoted = append(quoted, '"')
	quoted = append(quoted, l.buf...)
	quoted = append(quoted, '"')
	var s string
	if err := json.Unmarshal(quoted, &s); err != nil {
		return l.errorf("a string with a wrong escape")
	}
	l.buf = append(l.buf[:0], s...)
	return nil
}

// num reads a number and checks it against the grammar of JSON. It returns
// the text of the number when that has at most limit bytes.
//
// The result is valid until the next call of a method of the lexer.
func (l *lexer) num(limit int) (text []byte, ok bool, err error) {
	// What was read last. The grammar says what can follow.
	const (
		start = iota
		minus
		zero     // the whole part is 0
		whole    // the whole part, not 0
		dot      // the point
		fraction // a digit after the point
		exponent // the letter e
		sign     // the sign of the exponent
		power    // a digit of the exponent
	)
	l.buf = l.buf[:0]
	fits := true
	state := start
	for {
		c, err := l.r.ReadByte()
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		next := -1
		if err == nil {
			digit, e := isDigit(c), c == 'e' || c == 'E'
			switch state {
			case start:
				switch {
				case c == '-':
					next = minus
				case c == '0':
					next = zero
				case digit:
					next = whole
				}
			case minus:
				switch {
				case c == '0':
					next = zero
				case digit:
					next = whole
				}
			case zero:
				switch {
				case c == '.':
					next = dot
				case e:
					next = exponent
				}
			case whole:
				switch {
				case digit:
					next = whole
				case c == '.':
					next = dot
				case e:
					next = exponent
				}
			case dot:
				if digit {
					next = fraction
				}
			case fraction:
				switch {
				case digit:
					next = fraction
				case e:
					next = exponent
				}
			case exponent:
				switch {
				case c == '+' || c == '-':
					next = sign
				case digit:
					next = power
				}
			case sign, power:
				if digit {
					next = power
				}
			}
		}
		if next < 0 {
			// The number ends before this byte, or at the end of the text.
			if err == nil {
				if err := l.r.UnreadByte(); err != nil {
					return nil, false, err
				}
			}
			break
		}
		state = next
		l.pos++
		if fits && len(l.buf) < limit {
			l.buf = append(l.buf, c)
		} else {
			fits = false
		}
	}
	switch state {
	case zero, whole, fraction, power:
		if !fits {
			return nil, false, nil
		}
		return l.buf, true, nil
	}
	return nil, false, l.errorf("a number that is not complete")
}

// short reads one value. It returns the value when it is a string whose text
// has at most limit bytes. It walks past a longer string and past a value of
// another kind, and ok is then false.
//
// The result is valid until the next call of a method of the lexer.
func (l *lexer) short(limit int) (val []byte, ok bool, err error) {
	c, err := l.peek()
	if err != nil {
		return nil, false, err
	}
	if c != '"' {
		return nil, false, l.skip()
	}
	return l.str(limit)
}

// text is short with a result that the caller can keep.
func (l *lexer) text(limit int) (val string, ok bool, err error) {
	b, ok, err := l.short(limit)
	if err != nil || !ok {
		return "", false, err
	}
	return string(b), true, nil
}

// name reads one value. It returns the value when it is a string of at most
// limit bytes. The limit counts the bytes of the string and not the bytes of
// its text in the file: an escape writes one byte of the string in up to six
// bytes of text, and a loader sees the string. It walks past a longer string
// and past a value of another kind, and ok is then false.
func (l *lexer) name(limit int) (val string, ok bool, err error) {
	b, ok, err := l.short(6 * limit)
	if err != nil || !ok || len(b) > limit {
		return "", false, err
	}
	return string(b), true, nil
}

// scalar reads one value. It returns the value when it is a string of at
// most limit bytes, a bool, or a number that a float64 holds: see Values for
// the type of a number. It walks past any other value, and ok is then false.
func (l *lexer) scalar(limit int) (val any, ok bool, err error) {
	c, err := l.peek()
	if err != nil {
		return nil, false, err
	}
	switch {
	case c == '"':
		s, ok, err := l.name(limit)
		if err != nil || !ok {
			return nil, false, err
		}
		return s, true, nil
	case c == 't' || c == 'f':
		word := "true"
		if c == 'f' {
			word = "false"
		}
		if err := l.literal(word); err != nil {
			return nil, false, err
		}
		return c == 't', true, nil
	case c == '-' || isDigit(c):
		text, ok, err := l.num(maxNumberBytes)
		if err != nil || !ok {
			return nil, false, err
		}
		val, ok = decodeNumber(text)
		return val, ok, nil
	}
	return nil, false, l.skip()
}

// number reads one value. It returns the value when it is a number that a
// float64 holds. It walks past a value of another kind, and ok is then false.
func (l *lexer) number() (val float64, ok bool, err error) {
	c, err := l.peek()
	if err != nil {
		return 0, false, err
	}
	if c != '-' && !isDigit(c) {
		return 0, false, l.skip()
	}
	text, ok, err := l.num(maxNumberBytes)
	if err != nil || !ok {
		return 0, false, err
	}
	// The text is a number by the grammar of JSON, so the one way to fail
	// is a number out of the range of a float64. ParseFloat returns that
	// as an infinity.
	val, _ = strconv.ParseFloat(string(text), 64)
	if math.IsInf(val, 0) {
		return 0, false, nil
	}
	return val, true, nil
}

// uint reads one value, which must be a whole number that is not negative and
// fits in 64 bits.
func (l *lexer) uint() (uint64, error) {
	c, err := l.peek()
	if err != nil {
		return 0, err
	}
	if !isDigit(c) {
		return 0, l.errorf("found %q, want a whole number that is not negative", c)
	}
	text, ok, err := l.num(maxNumberBytes)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, l.errorf("a number of more than %d digits", maxNumberBytes)
	}
	var n uint64
	for _, c := range text {
		if !isDigit(c) {
			return 0, l.errorf("the number %s is not a whole number", text)
		}
		d := uint64(c - '0')
		if n > (math.MaxUint64-d)/10 {
			return 0, l.errorf("the number %s does not fit in 64 bits", text)
		}
		n = n*10 + d
	}
	return n, nil
}

// present reads one value and reports whether it is anything but null.
func (l *lexer) present() (bool, error) {
	c, err := l.peek()
	if err != nil {
		return false, err
	}
	return c != 'n', l.skip()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
