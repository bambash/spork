package checkpoint

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
)

// walk reads one whole JSON text with the lexer and checks only its syntax.
func walk(text string) error {
	return walkFrom(strings.NewReader(text))
}

func walkFrom(r io.Reader) error {
	l := newLexer(r)
	if err := l.skip(); err != nil {
		return err
	}
	return l.end()
}

// The lexer must accept what encoding/json accepts, and nothing else.
func TestLexerAgreesWithEncodingJSON(t *testing.T) {
	texts := []string{
		// Values of every kind.
		`{}`, `[]`, `""`, `0`, `-0`, `7`, `-12`, `1.5`, `0.001`, `1e3`, `1E+2`, `1.5e-3`, `-0.0e0`,
		`true`, `false`, `null`,
		`{"a":1}`, `{"a":1,"b":[true,false,null],"c":{"d":"e"}}`, `[1,2,3]`, `[[],[[]],{}]`,
		`"plain"`, `"with \"quotes\" and \\ and \/"`, `"\b\f\n\r\t"`, `"\u00e9\u00E9"`, `"\ud83d\ude00"`, `"\ud83d"`,
		"\"caf\u00e9\"", "\"\xff\xfe\"", `"{[,:]}"`,
		// White space.
		" \t\r\n{ \"a\" : [ 1 , 2 ] , \"b\" : { } } \n", "[\n]", "{\n}", " 1 ",
		"123456789012345678901234567890", "1e999", "0.000000000000000000000000000001",
		// Not JSON.
		``, ` `, `{`, `}`, `[`, `]`, `{]`, `[}`, `[1,]`, `[,1]`, `[,]`, `[1 2]`, `[1,,2]`,
		`{"a":1,}`, `{,"a":1}`, `{"a"}`, `{"a":}`, `{"a" 1}`, `{a:1}`, `{'a':1}`, `{1:2}`, `{"a":1 "b":2}`,
		`{"a":1]`, `[1}`, `{"a":1}}`, `[1]]`, `{} x`, `1 2`, `[] []`,
		`01`, `-01`, `1.`, `.5`, `-`, `+1`, `1e`, `1e+`, `1e-`, `1.e3`, `--1`, `0x10`, `1_000`, `-a`,
		`tru`, `truex`, `True`, `fals`, `nul`, `nulll`, `NaN`, `Infinity`, `-Infinity`, `undefined`,
		`"open`, `"bad \x escape"`, `"\u12g4"`, `"\u12"`, `"\`, "\"line\nbreak\"", "\"tab\tin\"", "\"nul\x00\"",
		`'single'`, `// note`, `/* note */ 1`, "\ufeff{}", "\x00", `{"a":1}` + "\x00",
	}
	for _, text := range texts {
		err := walk(text)
		if want := json.Valid([]byte(text)); (err == nil) != want {
			t.Errorf("walk(%q): error = %v, but json.Valid = %v", text, err, want)
		}
		if err != nil && !errors.Is(err, ErrCorrupt) {
			t.Errorf("walk(%q): the error %v is not ErrCorrupt", text, err)
		}
	}
}

func TestLexerLimitsTheDepth(t *testing.T) {
	for _, open := range []string{"[", `{"a":`} {
		shut := "]"
		if open != "[" {
			shut = "}"
		}
		deep := func(depth int) string {
			return strings.Repeat(open, depth) + "1" + strings.Repeat(shut, depth)
		}
		if err := walk(deep(maxDepth)); err != nil {
			t.Errorf("%d levels of %q: %v", maxDepth, open, err)
		}
		err := walk(deep(maxDepth + 1))
		if !errors.Is(err, errTooDeep) || !errors.Is(err, ErrCorrupt) {
			t.Errorf("%d levels of %q: error = %v, want errTooDeep", maxDepth+1, open, err)
		}
		// A text of nothing but open brackets must not use the stack.
		if err := walk(strings.Repeat(open, 100_000)); !errors.Is(err, errTooDeep) {
			t.Errorf("100000 levels of %q: error = %v, want errTooDeep", open, err)
		}
	}
}

func TestLexerText(t *testing.T) {
	tests := []struct {
		text   string
		limit  int
		want   string
		wantOK bool
	}{
		{`"tern"`, 16, "tern", true},
		{`""`, 16, "", true},
		{`""`, 0, "", true},
		{`"tern"`, 4, "tern", true},
		{`"terns"`, 4, "", false},
		{`"a\"b\\c\/d\n"`, 16, "a\"b\\c/d\n", true},
		{`"\u0074ern"`, 16, "tern", true},
		{`"\ud83d\ude00"`, 16, "\U0001F600", true},
		{`"\ud83d"`, 16, "\uFFFD", true},
		// The limit counts the text in the file, with its escapes.
		{`"\u0074\u0065\u0072\u006e"`, 23, "", false},
		{`"\u0074\u0065\u0072\u006e"`, 24, "tern", true},
		{"\"caf\xc3\xa9\"", 16, "caf\u00e9", true},
		{"\"bad\xff\"", 16, "bad\uFFFD", true},
		{"\"bad\xff\xfe\"", 16, "bad\uFFFD\uFFFD", true},
		{"\"\xe2\x82\"", 16, "\uFFFD\uFFFD", true},
		{"\"bad\xff\\n\"", 16, "bad\uFFFD\n", true},
		// A value of another kind is walked past.
		{`12`, 16, "", false},
		{`null`, 16, "", false},
		{`["tern"]`, 16, "", false},
		{`{"a":"tern"}`, 16, "", false},
	}
	for _, tt := range tests {
		l := newLexer(strings.NewReader(tt.text))
		got, ok, err := l.text(tt.limit)
		if err == nil {
			err = l.end()
		}
		if err != nil || got != tt.want || ok != tt.wantOK {
			t.Errorf("text(%s, %d) = %q, %v, %v, want %q, %v", tt.text, tt.limit, got, ok, err, tt.want, tt.wantOK)
		}
	}
}

// The limit of a name counts the string, as a loader sees it, and not the
// text of the string in the file.
func TestLexerName(t *testing.T) {
	tests := []struct {
		text   string
		limit  int
		want   string
		wantOK bool
	}{
		{`"tern"`, 4, "tern", true},
		{`"terns"`, 4, "", false},
		{`""`, 0, "", true},
		{`"\u0074\u0065\u0072\u006e"`, 4, "tern", true},
		{`"\u0074\u0065\u0072\u006e\u0073"`, 4, "", false},
		{`"\n\t\"\\"`, 4, "\n\t\"\\", true},
		// Twelve bytes of text for a string of four bytes.
		{`"\ud83d\ude00"`, 4, "\U0001F600", true},
		{`"\ud83d\ude00"`, 3, "", false},
		{`"a\ud83d\ude00"`, 4, "", false},
		{"\"caf\xc3\xa9\"", 5, "caf\u00e9", true},
		{"\"caf\xc3\xa9\"", 4, "", false},
		// A byte that is not UTF-8 becomes a character of three bytes.
		{"\"\xff\"", 3, "\uFFFD", true},
		{"\"\xff\"", 2, "", false},
		{"\"\xff\xff\"", 3, "", false},
		// A value of another kind is walked past.
		{`7`, 4, "", false},
		{`null`, 4, "", false},
		{`["tern"]`, 4, "", false},
		{`{"a":"tern"}`, 4, "", false},
	}
	for _, tt := range tests {
		l := newLexer(strings.NewReader(tt.text))
		got, ok, err := l.name(tt.limit)
		if err == nil {
			err = l.end()
		}
		if err != nil || got != tt.want || ok != tt.wantOK {
			t.Errorf("name(%s, %d) = %q, %v, %v, want %q, %v", tt.text, tt.limit, got, ok, err, tt.want, tt.wantOK)
		}
	}
	for _, text := range []string{`"open`, `"bad \x escape"`, `nul`, ``} {
		if _, _, err := newLexer(strings.NewReader(text)).name(4); !errors.Is(err, ErrCorrupt) {
			t.Errorf("name(%s): error = %v, want ErrCorrupt", text, err)
		}
	}
}

func TestLexerScalar(t *testing.T) {
	const limit = 8
	tests := []struct {
		text   string
		want   any
		wantOK bool
	}{
		{`"tern"`, "tern", true},
		{`""`, "", true},
		{`"12345678"`, "12345678", true},
		{`"123456789"`, nil, false},
		{`"\u0031\u0032\u0033\u0034\u0035\u0036\u0037\u0038"`, "12345678", true},
		{`true`, true, true},
		{`false`, false, true},
		// A whole number keeps all its digits when 64 bits hold them.
		{`7`, int64(7), true},
		{`-7`, int64(-7), true},
		{`-0`, int64(0), true},
		{`9223372036854775807`, int64(math.MaxInt64), true},
		{`-9223372036854775808`, int64(math.MinInt64), true},
		{`9223372036854775808`, uint64(1 << 63), true},
		{`18446744073709551615`, uint64(math.MaxUint64), true},
		{`18446744073709551616`, 18446744073709551616.0, true},
		{`-9223372036854775809`, -9223372036854775809.0, true},
		{`7.0`, 7.0, true},
		{`1e2`, 100.0, true},
		{`0e0`, 0.0, true},
		{`-1.5E-3`, -0.0015, true},
		{`1e999`, nil, false},
		{`-1e999`, nil, false},
		{strings.Repeat("9", maxNumberBytes), 1e64, true},
		{strings.Repeat("9", maxNumberBytes+1), nil, false},
		// A value that is no scalar is walked past.
		{`null`, nil, false},
		{`[1, "a"]`, nil, false},
		{`{"a": 1}`, nil, false},
	}
	for _, tt := range tests {
		l := newLexer(strings.NewReader(tt.text))
		got, ok, err := l.scalar(limit)
		if err == nil {
			err = l.end()
		}
		if err != nil || got != tt.want || ok != tt.wantOK {
			t.Errorf("scalar(%s) = %#v, %v, %v, want %#v, %v", tt.text, got, ok, err, tt.want, tt.wantOK)
		}
	}
	for _, text := range []string{``, `tru`, `fals`, `nul`, `x`, `-`, `1.`, `"open`, `[1,`, `{"a"`} {
		if _, _, err := newLexer(strings.NewReader(text)).scalar(limit); !errors.Is(err, ErrCorrupt) {
			t.Errorf("scalar(%s): error = %v, want ErrCorrupt", text, err)
		}
	}
}

func TestLexerNumber(t *testing.T) {
	tests := []struct {
		text   string
		want   float64
		wantOK bool
	}{
		{`0`, 0, true},
		{`-0`, math.Copysign(0, -1), true},
		{`65536`, 65536, true},
		{`0.7`, 0.7, true},
		{`-1.5e-3`, -0.0015, true},
		{`1e+30`, 1e30, true},
		{`1000000000000000019884624838656`, 1e30, true},
		{`1e999`, 0, false},
		{`-1e999`, 0, false},
		{strings.Repeat("9", maxNumberBytes), 1e64, true},
		{strings.Repeat("9", maxNumberBytes+1), 0, false},
		{`"7"`, 0, false},
		{`true`, 0, false},
		{`null`, 0, false},
		{`[7]`, 0, false},
	}
	for _, tt := range tests {
		l := newLexer(strings.NewReader(tt.text))
		got, ok, err := l.number()
		if err == nil {
			err = l.end()
		}
		if err != nil || got != tt.want || math.Signbit(got) != math.Signbit(tt.want) || ok != tt.wantOK {
			t.Errorf("number(%s) = %v, %v, %v, want %v, %v", tt.text, got, ok, err, tt.want, tt.wantOK)
		}
	}
}

func TestLexerUint(t *testing.T) {
	tests := []struct {
		text   string
		want   uint64
		wantOK bool
	}{
		{`0`, 0, true},
		{`7`, 7, true},
		{`4294967296`, 1 << 32, true},
		{`18446744073709551615`, math.MaxUint64, true},
		{`18446744073709551616`, 0, false},
		{`99999999999999999999`, 0, false},
		{strings.Repeat("1", maxNumberBytes+1), 0, false},
		{`-1`, 0, false},
		{`-0`, 0, false},
		{`1.0`, 0, false},
		{`1e3`, 0, false},
		{`"7"`, 0, false},
		{`null`, 0, false},
		{`[7]`, 0, false},
	}
	for _, tt := range tests {
		l := newLexer(strings.NewReader(tt.text))
		got, err := l.uint()
		if tt.wantOK {
			if err != nil || got != tt.want {
				t.Errorf("uint(%s) = %d, %v, want %d", tt.text, got, err, tt.want)
			}
			continue
		}
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("uint(%s) = %d, %v, want ErrCorrupt", tt.text, got, err)
		}
	}
}

func TestLexerPresent(t *testing.T) {
	tests := map[string]bool{`null`: false, `{}`: true, `{"a":null}`: true, `[]`: true, `""`: true, `0`: true, `false`: true}
	for text, want := range tests {
		l := newLexer(strings.NewReader(text))
		got, err := l.present()
		if err == nil {
			err = l.end()
		}
		if err != nil || got != want {
			t.Errorf("present(%s) = %v, %v, want %v", text, got, err, want)
		}
	}
	if _, err := newLexer(strings.NewReader(`nul`)).present(); !errors.Is(err, ErrCorrupt) {
		t.Errorf("present(nul): error = %v, want ErrCorrupt", err)
	}
}

func TestLexerMembers(t *testing.T) {
	long := strings.Repeat("k", maxKeyBytes+1)
	text := `{"first": 1, "": 2, "esc\u0061ped": 3, "` + long + `": 4, "` + long[1:] + `": 5, "last": [6]}`
	l := newLexer(strings.NewReader(text))
	if err := l.enter('{'); err != nil {
		t.Fatal(err)
	}
	type member struct {
		key   string
		isNil bool
		value uint64
	}
	var got []member
	for {
		key, more, err := l.member()
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
		m := member{key: string(key), isNil: key == nil}
		if m.key == "last" {
			if err := l.skip(); err != nil {
				t.Fatal(err)
			}
		} else if m.value, err = l.uint(); err != nil {
			t.Fatal(err)
		}
		got = append(got, m)
	}
	if err := l.end(); err != nil {
		t.Fatal(err)
	}
	// A key over the limit is nil and matches no name. An empty key is not nil.
	want := []member{{"first", false, 1}, {"", false, 2}, {"escaped", false, 3}, {"", true, 4}, {long[1:], false, 5}, {"last", false, 0}}
	if len(got) != len(want) {
		t.Fatalf("read %d members, want %d", len(got), len(want))
	}
	for n := range want {
		if got[n] != want[n] {
			t.Errorf("member %d = %+v, want %+v", n, got[n], want[n])
		}
	}
}

func TestLexerElements(t *testing.T) {
	l := newLexer(strings.NewReader(` [ 3 , 1 , 2 ] `))
	if err := l.enter('['); err != nil {
		t.Fatal(err)
	}
	var got []uint64
	for {
		more, err := l.element()
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
		n, err := l.uint()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if err := l.end(); err != nil || len(got) != 3 || got[0] != 3 || got[1] != 1 || got[2] != 2 {
		t.Errorf("elements = %v, %v, want [3 1 2]", got, err)
	}

	if err := newLexer(strings.NewReader(`{"a":1}`)).enter('['); !errors.Is(err, ErrCorrupt) {
		t.Errorf("enter('[') on an object: error = %v, want ErrCorrupt", err)
	}
}

// The lexer must not hold a token that it only walks past, however long.
func TestLexerDoesNotHoldLongTokens(t *testing.T) {
	const size = 1 << 20
	texts := map[string]string{
		"string": `"` + strings.Repeat("s", size) + `"`,
		"key":    `{"` + strings.Repeat("k", size) + `":1}`,
		"number": strings.Repeat("7", size),
		"array":  "[" + strings.Repeat("0,", size/2) + "0]",
		"nested": "[" + strings.Repeat(`{"a":[]},`, size/9) + "1]",
	}
	for name, text := range texts {
		var err error
		got := allocated(func() { err = walk(text) })
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		// The read buffer is 64 KiB.
		if limit := uint64(256 << 10); got > limit {
			t.Errorf("%s: the walk of %d bytes allocated %d, want at most %d", name, len(text), got, limit)
		}
	}

	// The methods that hand a token over do not hold a long one either.
	got := allocated(func() {
		if _, ok, err := newLexer(strings.NewReader(texts["string"])).text(maxTextBytes); ok || err != nil {
			t.Errorf("text of a long string = %v, %v", ok, err)
		}
		if _, ok, err := newLexer(strings.NewReader(texts["number"])).number(); ok || err != nil {
			t.Errorf("number of a long number = %v, %v", ok, err)
		}
		if _, err := newLexer(strings.NewReader(texts["number"])).uint(); !errors.Is(err, ErrCorrupt) {
			t.Errorf("uint of a long number: error = %v, want ErrCorrupt", err)
		}
	})
	if limit := uint64(512 << 10); got > limit {
		t.Errorf("the reads of long tokens allocated %d, want at most %d", got, limit)
	}
}

// brokenReader gives its text and then fails.
type brokenReader struct {
	text string
	err  error
}

func (b *brokenReader) Read(p []byte) (int, error) {
	if b.text == "" {
		return 0, b.err
	}
	n := copy(p, b.text)
	b.text = b.text[n:]
	return n, nil
}

func TestLexerReturnsTheReadError(t *testing.T) {
	failure := errors.New("the disk went away")
	texts := []string{``, `{"a":`, `{"a":"text`, `{"a":12`, `[1,`, `[tru`, `{"a":1}`, ` `}
	for _, text := range texts {
		// With a reader that fails where the text ends, the failure is the
		// error, and not a report about the text.
		got := walkFrom(&brokenReader{text: text, err: failure})
		if !errors.Is(got, failure) || errors.Is(got, ErrCorrupt) {
			t.Errorf("text %q with a failing reader: error = %v, want the read error", text, got)
		}
	}

	// A reader that ends with io.EOF is the end of the text.
	if err := walkFrom(&brokenReader{text: `{"a":1}`, err: io.EOF}); err != nil {
		t.Errorf("a reader that ends: %v", err)
	}
}
