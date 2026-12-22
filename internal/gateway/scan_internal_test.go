package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// The reference below is the decoder that scanBody replaces. The fuzz target
// and the table tests compare the scan with it, so the two accept and refuse
// the same bodies with the same model and the same stream flag.

// referenceFindModel is the model reader of the gateway before the scan. It
// also returns the raw length of the last model text, with its quotes and
// escapes, which the scan must match against maxRawModel.
func referenceFindModel(body []byte) (name string, named bool, rawLen int, err error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", false, 0, errNotJSONObject
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", false, 0, errNotJSONObject
		}
		key, _ := tok.(string)
		if key != "model" {
			if err := referenceSkipValue(dec); err != nil {
				if errors.Is(err, errTooDeep) {
					return "", false, 0, err
				}
				return "", false, 0, errNotJSONObject
			}
			continue
		}
		// The offset after the key. The value starts at its first quote, and
		// only a colon and white space come before it.
		before := int(dec.InputOffset())
		vtok, err := dec.Token()
		if err != nil {
			return "", false, 0, errNotJSONObject
		}
		text, isText := vtok.(string)
		if !isText {
			return "", false, 0, errModelNotText
		}
		after := int(dec.InputOffset())
		start := before + bytes.IndexByte(body[before:after], '"')
		name, named, rawLen = text, true, after-start
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return "", false, 0, errNotJSONObject
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", false, 0, errNotJSONObject
	}
	return name, named, rawLen, nil
}

// referenceSkipValue is the value reader of the gateway before the scan.
func referenceSkipValue(dec *json.Decoder) error {
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
				if depth+1 > maxDepth {
					return errTooDeep
				}
			default:
				depth--
			}
		}
		if depth == 0 {
			return nil
		}
	}
}

// referenceWantsStream is the stream reader of the gateway before the scan.
func referenceWantsStream(body []byte) bool {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return false
	}
	return bytes.Equal(bytes.TrimSpace(top["stream"]), []byte("true"))
}

// oneByteChunks splits body into chunks of one byte each.
func oneByteChunks(body []byte) [][]byte {
	var out [][]byte
	for i := range body {
		out = append(out, body[i:i+1])
	}
	return out
}

// sameClass reports whether err is the error class that findModel gives.
func sameClass(got, want error) bool {
	for _, class := range []error{errTooDeep, errModelNotText, errNotJSONObject} {
		if errors.Is(want, class) {
			return errors.Is(got, class)
		}
	}
	return got == nil && want == nil
}

// checkAgainstReference runs the scan over body in the given chunks and compares
// it with the reference. A model text whose raw form is longer than
// maxRawModel gives longModel, and every other model text gives its name.
func checkAgainstReference(t *testing.T, body []byte, chunks [][]byte) {
	t.Helper()
	refName, refNamed, refRaw, refErr := referenceFindModel(body)
	got, err := scanBody(chunks)
	if !sameClass(err, refErr) {
		t.Fatalf("body %q: error = %v, reference error = %v", body, err, refErr)
	}
	if err != nil {
		if got != (bodyFacts{}) {
			t.Fatalf("body %q: facts with an error: %+v", body, got)
		}
		return
	}
	if got.named != refNamed {
		t.Fatalf("body %q: named = %v, reference %v", body, got.named, refNamed)
	}
	if refRaw > maxRawModel {
		if got.model != longModel {
			t.Fatalf("body %q: model = %q, want longModel for a raw text of %d bytes", body, got.model, refRaw)
		}
	} else if got.model != refName {
		t.Fatalf("body %q: model = %q, reference %q", body, got.model, refName)
	}
	if want := referenceWantsStream(body); got.stream != want {
		t.Fatalf("body %q: stream = %v, reference %v", body, got.stream, want)
	}
}

// bodyCases are bodies with the answers that the reference gives. The table
// names the cases that the scan has to get right on purpose.
var bodyCases = []struct {
	name string
	body string
	// want is the model, and wantErr says the body is refused.
	want    string
	named   bool
	stream  bool
	wantErr bool
}{
	{name: "a model", body: `{"model":"a"}`, want: "a", named: true},
	{name: "the model after other fields", body: `{"messages":[{"model":"inner"}],"x":{"model":"deep"},"model":"a","n":1.5e3}`, want: "a", named: true},
	{name: "only a nested model", body: `{"messages":[{"model":"inner"}]}`},
	{name: "no model", body: `{}`},
	{name: "another case of the key", body: `{"Model":"a","MODEL":"b"}`},
	{name: "two keys, the last counts", body: `{"model":"a","model":"b"}`, want: "b", named: true},
	{name: "an escaped key", body: `{"mod\u0065l":"a"}`, want: "a", named: true},
	{name: "an escaped name", body: `{"model":"a\u0062"}`, want: "ab", named: true},
	{name: "an escaped quote in the name", body: `{"model":"a\"b"}`, want: `a"b`, named: true},
	{name: "an invalid utf-8 name", body: "{\"model\":\"a\xff\"}", want: "a\uFFFD", named: true},
	{name: "spaces", body: " \n{ \"model\" : \"a\" }\r\n\t", want: "a", named: true},
	{name: "a number", body: `{"model":1}`, wantErr: true},
	{name: "a literal number after the model", body: `{"model":1x}`, wantErr: true},
	{name: "a broken number as the model", body: `{"model":1.}`, wantErr: true},
	{name: "null", body: `{"model":null}`, wantErr: true},
	{name: "an object", body: `{"model":{}}`, wantErr: true},
	{name: "an array", body: `{"model":[]}`, wantErr: true},
	{name: "a model that is first not text, then text", body: `{"model":1,"model":"a"}`, wantErr: true},
	{name: "a model that is first text, then not", body: `{"model":"a","model":1}`, wantErr: true},
	{name: "an array at the top", body: `[]`, wantErr: true},
	{name: "a top-level string", body: `"model"`, wantErr: true},
	{name: "empty", body: ``, wantErr: true},
	{name: "only spaces", body: "  \n", wantErr: true},
	{name: "cut", body: `{"model":"a"`, wantErr: true},
	{name: "trailing", body: `{"model":"a"}{}`, wantErr: true},
	{name: "a NUL after the end", body: "{\"model\":\"a\"}\x00", wantErr: true},
	{name: "a bad value after the model", body: `{"model":"a","x":}`, wantErr: true},
	{name: "a trailing comma", body: `{"model":"a","x":1,}`, wantErr: true},
	{name: "a trailing comma in an array", body: `{"x":[1,],"model":"a"}`, wantErr: true},
	{name: "a missing comma", body: `{"a":1 "model":"a"}`, wantErr: true},
	{name: "a missing colon", body: `{"a" 1}`, wantErr: true},
	{name: "a key that is not a text", body: `{1:2}`, wantErr: true},
	{name: "a leading zero", body: `{"x":01,"model":"a"}`, wantErr: true},
	{name: "a dot without digits", body: `{"x":1.,"model":"a"}`, wantErr: true},
	{name: "an exponent without digits", body: `{"x":1e,"model":"a"}`, wantErr: true},
	{name: "a sign without digits", body: `{"x":-,"model":"a"}`, wantErr: true},
	{name: "a broken true", body: `{"x":tru,"model":"a"}`, wantErr: true},
	{name: "a broken null", body: `{"x":nul,"model":"a"}`, wantErr: true},
	{name: "a control byte in a key", body: "{\"mo\x01del\":\"a\"}", wantErr: true},
	{name: "a control byte in a name", body: "{\"model\":\"a\x01\"}", wantErr: true},
	{name: "a bad escape in a name", body: `{"model":"a\x"}`, wantErr: true},
	{name: "a short unicode escape", body: `{"model":"a\u00"}`, wantErr: true},
	{name: "a model nested in an array", body: `{"model":["a"]}`, wantErr: true},
	{name: "depth at the limit", body: `{"x":` + strings.Repeat("[", maxDepth-1) + strings.Repeat("]", maxDepth-1) + `,"model":"a"}`, want: "a", named: true},
	{name: "depth over the limit", body: `{"x":` + strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth) + `,"model":"a"}`, wantErr: true},
	{name: "a surrogate pair in a value", body: `{"x":"\ud83d\ude00","model":"a"}`, want: "a", named: true},
	{name: "a surrogate pair in a key", body: `{"\ud83d\ude00":1,"model":"a"}`, want: "a", named: true},
	{name: "an escaped slash", body: `{"x":"a\/b","model":"a"}`, want: "a", named: true},
	{name: "a multi-byte character in a key", body: `{"ключ":1,"model":"a"}`, want: "a", named: true},
	{name: "an escaped key", body: `{"\u006dodel":"a"}`, want: "a", named: true},
	{name: "a negative number", body: `{"x":-12.5,"model":"a"}`, want: "a", named: true},
	{name: "a signed exponent", body: `{"x":1.5E-3,"y":2e+2,"model":"a"}`, want: "a", named: true},
	{name: "a skipped null", body: `{"x":null,"model":"a"}`, want: "a", named: true},
	{name: "skipped literals", body: `{"x":true,"y":false,"stream":false,"model":"a"}`, want: "a", named: true},
	{name: "nested arrays and objects", body: `{"x":[[1,{"a":[]}],{}],"model":"a"}`, want: "a", named: true},
	{name: "a huge number", body: `{"x":1e999,"model":"a"}`, want: "a", named: true},
	{name: "a stream", body: `{"stream":true}`, stream: true},
	{name: "a stream with spaces", body: `{"model":"a","stream": true }`, want: "a", named: true, stream: true},
	{name: "a stream that is false, then true", body: `{"stream":false,"stream":true}`, stream: true},
	{name: "a stream that is true, then false", body: `{"stream":true,"stream":false}`},
	{name: "a stream that is a text", body: `{"stream":"true"}`},
	{name: "a stream with a case", body: `{"Stream":true}`},
	{name: "a stream nested", body: `{"a":{"stream":true}}`},
	{name: "an escaped stream key", body: `{"str\u0065am":true}`, stream: true},
	{name: "a stream that is not a literal", body: `{"stream":trueX}`, wantErr: true},
}

func TestScanBody(t *testing.T) {
	for _, tt := range bodyCases {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(tt.body)
			for _, chunks := range [][][]byte{{body}, oneByteChunks(body)} {
				checkAgainstReference(t, body, chunks)
				got, err := scanBody(chunks)
				if (err != nil) != tt.wantErr {
					t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
				}
				if err == nil && (got.model != tt.want || got.named != tt.named || got.stream != tt.stream) {
					t.Errorf("facts = %+v, want model %q named %v stream %v", got, tt.want, tt.named, tt.stream)
				}
			}
		})
	}
}

// TestScanBodyLongModel checks the edge of the model text. A text that is
// 4096 bytes with its quotes is kept; one byte more is not.
func TestScanBodyLongModel(t *testing.T) {
	keep := strings.Repeat("a", maxRawModel-2)
	long := strings.Repeat("a", maxRawModel-1)
	got, err := scanBody([][]byte{[]byte(`{"model":"` + keep + `"}`)})
	if err != nil || got.model != keep {
		t.Fatalf("a model of %d bytes: model length %d, err %v", len(keep), len(got.model), err)
	}
	got, err = scanBody(oneByteChunks([]byte(`{"model":"` + long + `"}`)))
	if err != nil || got.model != longModel || !got.named {
		t.Fatalf("a model of %d bytes: facts %+v, err %v", len(long), got, err)
	}
	// A later model field still counts after a long one.
	got, err = scanBody([][]byte{[]byte(`{"model":"` + long + `","model":"b"}`)})
	if err != nil || got.model != "b" {
		t.Fatalf("a short model after a long one: facts %+v, err %v", got, err)
	}
	// The rest of the body is still read: a broken end refuses a long model.
	if _, err := scanBody([][]byte{[]byte(`{"model":"` + long + `"} x`)}); err == nil {
		t.Fatal("a body with a long model and a broken end is accepted")
	}
	// An escape counts as its raw bytes. 700 times \u0061 is 4,202 raw bytes
	// with the quotes, and it decodes to 700 bytes. The scan keeps no raw
	// text of that size, so it gives the marker.
	escaped := strings.Repeat(`\u0061`, 700)
	body := []byte(`{"model":"` + escaped + `"}`)
	got, err = scanBody([][]byte{body})
	if err != nil || got.model != longModel || !got.named {
		t.Fatalf("700 escaped bytes: facts %+v, err %v", got, err)
	}
	checkAgainstReference(t, body, [][]byte{body})
	checkAgainstReference(t, body, oneByteChunks(body))
}

// TestScanBodyRefusesDeepNesting checks the depth limit that findModel had.
func TestScanBodyRefusesDeepNesting(t *testing.T) {
	_, err := scanBody([][]byte{[]byte(`{"x":` + strings.Repeat("[", 1000))})
	if !errors.Is(err, errTooDeep) {
		t.Fatalf("err = %v, want errTooDeep", err)
	}
	if p := modelProblem(err); p.status != 400 || !strings.Contains(p.message, "128") {
		t.Errorf("problem = %+v", p)
	}
}

// TestScanBodySplitsAtEveryBorder cuts each case at every border, and into
// one-byte chunks. The result must be the same as with one chunk.
func TestScanBodySplitsAtEveryBorder(t *testing.T) {
	for _, tt := range bodyCases {
		body := []byte(tt.body)
		if len(body) > 200 {
			continue
		}
		want, wantErr := scanBody([][]byte{body})
		for cut := 0; cut <= len(body); cut++ {
			var chunks [][]byte
			if cut > 0 {
				chunks = append(chunks, body[:cut])
			}
			if cut < len(body) {
				chunks = append(chunks, body[cut:])
			}
			got, err := scanBody(chunks)
			if !sameClass(err, wantErr) || got != want {
				t.Fatalf("%s cut at %d: facts %+v, err %v; want %+v, err %v", tt.name, cut, got, err, want, wantErr)
			}
		}
	}
}

// TestScanBodyDoesNotCopyALargeString scans a body with an 8 MiB text. The
// scan allocates a few times, not once for each byte of the text.
func TestScanBodyDoesNotCopyALargeString(t *testing.T) {
	big := strings.Repeat("x", 8<<20)
	body := []byte(`{"messages":"` + big + `","model":"a"}`)
	chunks := [][]byte{body[:len(body)/2], body[len(body)/2:]}
	allocs := testing.AllocsPerRun(5, func() {
		if got, err := scanBody(chunks); err != nil || got.model != "a" {
			t.Fatalf("facts %+v, err %v", got, err)
		}
	})
	if allocs > 10 {
		t.Errorf("the scan allocates %.0f times, want at most 10", allocs)
	}
}

// FuzzScanBody compares the scan with the reference for any body, in one
// chunk and in one-byte chunks.
func FuzzScanBody(f *testing.F) {
	for _, tt := range bodyCases {
		// The long cases are kept as table tests. The fuzzer minimizes a long
		// seed slowly, and that stalls the run.
		if len(tt.body) <= 1000 {
			f.Add([]byte(tt.body))
		}
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		checkAgainstReference(t, body, [][]byte{body})
		checkAgainstReference(t, body, oneByteChunks(body))
		if _, err := scanBody([][]byte{body}); err == nil && !json.Valid(body) {
			t.Errorf("the scan accepted a body that is not JSON: %q", body)
		}
	})
}

// TestScanBodyAllocatesNoBufferForEachKey scans a body with 100,000 repeats of
// one key, and a body with 100,000 other short keys. The scan reuses one buffer
// for keys and one for the model value, so its allocations stay under a bound
// that does not grow with the number of keys.
func TestScanBodyAllocatesNoBufferForEachKey(t *testing.T) {
	repeated := []byte(`{` + strings.Repeat(`"model":"m",`, 100000) + `"x":1}`)
	others := []byte(`{` + strings.Repeat(`"k":1,`, 100000) + `"model":"m"}`)
	// Nested keys and long texts that come before the model are skipped. Each
	// skipped text must not get a buffer of its own.
	nested := []byte(`{"list":[` + strings.Repeat(`{"k":1},`, 100000) + `{"k":1}],"model":"m"}`)
	longTexts := []byte(`{"list":[` + strings.Repeat(`"`+strings.Repeat("x", 5000)+`",`, 999) +
		`"` + strings.Repeat("x", 5000) + `"],"model":"m"}`)
	for _, tt := range []struct {
		name string
		body []byte
	}{
		{"a repeated model key", repeated},
		{"100,000 other short keys", others},
		{"100,000 repeated nested keys", nested},
		{"1,000 long string values", longTexts},
	} {
		t.Run(tt.name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(3, func() {
				if got, err := scanBody([][]byte{tt.body}); err != nil || got.model != "m" {
					t.Fatalf("facts %+v, err %v", got, err)
				}
			})
			if allocs >= 50 {
				t.Errorf("the scan allocates %.0f times, want fewer than 50", allocs)
			}
		})
	}
}

// TestScanBodyRefusesAnUnclosedNest checks a body that nests 100,000 levels
// and never closes them. The depth limit refuses it before the end.
func TestScanBodyRefusesAnUnclosedNest(t *testing.T) {
	body := []byte(`{"x":` + strings.Repeat("[", 100000))
	checkAgainstReference(t, body, [][]byte{body})
	if _, err := scanBody([][]byte{body}); !errors.Is(err, errTooDeep) {
		t.Fatalf("err = %v, want errTooDeep", err)
	}
}

// TestScanBodyFindsTheModelText checks the range of the last top-level model
// text: it holds the text with its quotes, whatever the chunks of the body.
func TestScanBodyFindsTheModelText(t *testing.T) {
	bodies := []struct {
		body, want string
	}{
		{`{"model":"coder"}`, `"coder"`},
		{`{"model": "coder" , "stream":true}`, `"coder"`},
		{`{"model":"first","messages":[{"model":"nested"}],"model":"tern-9b"}`, `"tern-9b"`},
		{`{"mod\u0065l":"x","model":"a\"b\u00e9"}`, `"a\"b\u00e9"`},
		{`{"messages":"model","model":""}`, `""`},
	}
	for _, tt := range bodies {
		data := []byte(tt.body)
		layouts := map[string][][]byte{"one chunk": {data}}
		single := make([][]byte, 0, len(data))
		for i := range data {
			single = append(single, data[i:i+1])
		}
		layouts["single bytes"] = single
		for i := 0; i <= len(data); i++ {
			layouts[fmt.Sprintf("a cut at %d", i)] = [][]byte{data[:i], data[i:]}
		}
		for name, chunks := range layouts {
			got, err := scanBody(chunks)
			if err != nil {
				t.Fatalf("%s: body %q: %v", name, tt.body, err)
			}
			if !got.named {
				t.Fatalf("%s: body %q: not named", name, tt.body)
			}
			if text := tt.body[got.modelFrom:got.modelTo]; text != tt.want {
				t.Errorf("%s: body %q: the range holds %q, want %q", name, tt.body, text, tt.want)
			}
		}
	}
}
