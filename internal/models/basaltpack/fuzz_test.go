package basaltpack

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// FuzzParse feeds arbitrary bytes and file names to Parse. Whatever the
// input, Parse must return without a panic, give an error of a known kind or
// none, and report only values that agree with each other.
func FuzzParse(f *testing.F) {
	le := binary.LittleEndian
	one := onePartPack(f).build()[0]
	three := threePartPack(f).build()
	version2 := onePartPack(f)
	version2.version = 2
	metaLater := testPack{version: 3, parts: 2, sections: []testSection{
		{name: "dense", data: make([]byte, 64)},
		{name: "meta", data: testMeta(f), part: 1},
	}}.build()[0]

	f.Add(one, "Tern-9B-NVFP4.basalt")
	f.Add(version2.build()[0], "Tern-9B-MXFP8.basalt")
	f.Add(three[0], "Osprey-70B-UD-IQ1_M-01.basalt")
	f.Add(three[1], "Osprey-70B-UD-IQ1_M-02.basalt")
	f.Add(metaLater, "Heron-12B-STQ-3.000bpw-01.basalt")
	f.Add(one[:headerSize], "")
	f.Add(one[:len(one)/2], "Tern-9B.basalt")
	f.Add([]byte(magic), "")
	f.Add([]byte{}, "")

	hugeCount := bytes.Clone(one)
	le.PutUint32(hugeCount[12:], math.MaxUint32)
	f.Add(hugeCount, "")
	hugeMeta := bytes.Clone(one)
	le.PutUint64(hugeMeta[16:], math.MaxInt64)
	le.PutUint64(sectionEntry(hugeMeta, 0)[72:], 1<<62)
	f.Add(hugeMeta, "")
	badOffset := bytes.Clone(one)
	le.PutUint64(sectionEntry(badOffset, 3)[64:], math.MaxUint64)
	f.Add(badOffset, "")

	f.Fuzz(func(t *testing.T, data []byte, name string) {
		size := int64(len(data))
		info, err := Parse(t.Context(), bytes.NewReader(data), size, name)
		if err != nil {
			if info != nil {
				t.Errorf("Parse returned an Info with the error %v", err)
			}
			// The input is in memory, so a read cannot fail: every error
			// must be one of the kinds of this package.
			if !errors.Is(err, ErrNotPack) && !errors.Is(err, ErrUnsupportedVersion) &&
				!errors.Is(err, ErrTruncated) && !errors.Is(err, ErrCorrupt) && !errors.Is(err, ErrNotFirstPart) {
				t.Errorf("Parse returned an error of no known kind: %v", err)
			}
			return
		}
		checkInfo(t, info, size)
	})
}

// checkInfo fails the test when the values of an Info from Parse do not
// agree with each other or with the size of the input.
func checkInfo(t *testing.T, info *Info, size int64) {
	t.Helper()
	if info.Version != 2 && info.Version != 3 {
		t.Errorf("Version = %d", info.Version)
	}
	if len(info.Parts) < 1 || len(info.Parts) > MaxParts {
		t.Fatalf("%d parts", len(info.Parts))
	}
	if info.Version == 2 && (len(info.Parts) != 1 || info.PackID != ([32]byte{})) {
		t.Errorf("a version 2 pack has %d parts and the ID %x", len(info.Parts), info.PackID)
	}
	var total int64
	for n, p := range info.Parts {
		if p.Index != n || p.StatedBytes < 0 || p.Path != "" {
			t.Errorf("part %d = %+v", n, p)
		}
		if wantPresent := n == 0; p.Present != wantPresent {
			t.Errorf("part %d: Present = %v", n, p.Present)
		}
		if total > math.MaxInt64-p.StatedBytes {
			t.Fatalf("the sizes of the parts overflow at part %d", n)
		}
		total += p.StatedBytes
	}
	if info.StatedBytes != total {
		t.Errorf("StatedBytes = %d, the parts add up to %d", info.StatedBytes, total)
	}
	if info.Parts[0].DiskBytes != size {
		t.Errorf("DiskBytes of the first part = %d, the input has %d", info.Parts[0].DiskBytes, size)
	}
	if got, want := info.Complete(), len(info.Parts) == 1 && info.Parts[0].StatedBytes == size; got != want {
		t.Errorf("Complete() = %v, want %v", got, want)
	}

	if len(info.Sections) > MaxSections {
		t.Fatalf("%d sections", len(info.Sections))
	}
	for n, s := range info.Sections {
		if len(s.Name) > sectionNameSize || s.Part < 0 || s.Part >= len(info.Parts) {
			t.Fatalf("section %d = %+v", n, s)
		}
		if s.Offset < 0 || s.Bytes < 0 || s.Bytes > info.Parts[s.Part].StatedBytes-s.Offset {
			t.Errorf("section %d = %+v is outside its part of %d bytes", n, s, info.Parts[s.Part].StatedBytes)
		}
	}
	if len(info.Drafters) > 5 {
		t.Errorf("Drafters = %v", info.Drafters)
	}
	if info.DiskBytes != size || info.StatedBytes != total {
		t.Errorf("DiskBytes, StatedBytes = %d, %d, want %d, %d", info.DiskBytes, info.StatedBytes, size, total)
	}
	for n, p := range info.Parts {
		if p.Mismatch != MismatchNone || (n > 0 && p.DiskBytes != 0) {
			t.Errorf("part %d = %+v from Parse, which sees one part", n, p)
		}
	}
	_, hasMeta := info.Section(metaSection)
	_, hasSection := info.Section("tokenizer/chat_template.jinja")
	switch info.ChatTemplateOrigin {
	case OriginHeader:
		if info.HasChatTemplate != hasSection || (!hasSection && hasMeta) {
			t.Errorf("HasChatTemplate = %v from the header, template section: %v, meta section: %v", info.HasChatTemplate, hasSection, hasMeta)
		}
	case OriginMetadata:
		if info.Meta == nil || hasSection {
			t.Errorf("HasChatTemplate from the meta section, Meta = %v, template section: %v", info.Meta, hasSection)
		}
	case OriginUnknown:
		if info.HasChatTemplate || info.Meta != nil || !hasMeta {
			t.Errorf("HasChatTemplate = %v with an unknown origin, Meta = %v, meta section: %v", info.HasChatTemplate, info.Meta, hasMeta)
		}
	default:
		t.Errorf("ChatTemplateOrigin = %q", info.ChatTemplateOrigin)
	}
	if _, err := json.Marshal(info); err != nil {
		t.Errorf("the Info does not encode as JSON: %v", err)
	}
	if (info.Quant != "") != (info.QuantOrigin == OriginFileName) || (info.Quant == "") != (info.QuantOrigin == OriginUnknown) {
		t.Errorf("Quant = %q with the origin %q", info.Quant, info.QuantOrigin)
	}

	if info.Meta == nil {
		return
	}
	meta, ok := info.Section(metaSection)
	if !ok || meta.Part != 0 || meta.Offset+meta.Bytes > size {
		t.Fatalf("Meta is set, the meta section is %+v (found %v)", meta, ok)
	}
	if int64(len(info.Meta.Raw)) > meta.Bytes || !json.Valid(info.Meta.Raw) {
		t.Errorf("Meta.Raw has %d bytes for a section of %d, valid JSON: %v", len(info.Meta.Raw), meta.Bytes, json.Valid(info.Meta.Raw))
	}
	if info.Meta.ContextLength < 0 || len(info.Meta.Sources) > maxSources {
		t.Errorf("ContextLength = %d, %d sources", info.Meta.ContextLength, len(info.Meta.Sources))
	}
	for _, src := range info.Meta.Sources {
		if src.Bytes < 0 {
			t.Errorf("source %+v", src)
		}
	}
}

// FuzzParseMeta compares the reader of the meta section with encoding/json.
// The reader walks the text by hand, so that a small section cannot make a
// large structure. It must still find what a plain decode finds.
func FuzzParseMeta(f *testing.F) {
	f.Add(testMeta(f))
	f.Add([]byte(`{"name":"Heron","name":"Tern","sources":[{},{"path":"a.gguf","size":"big"},7],"license":"apache-2.0"}`))
	f.Add([]byte(`{"gguf_kv":{"a":1,"a":[1],"b":-0,"c":1e400,"d":18446744073709551615,"e":0.5,"f":true,"g":null,"tokenizer.chat_template":""}}`))
	f.Add([]byte(`{"gguf\u005fkv":{"general.\u0061rchitecture":"tern","tern.context_length":4.0e3,"bad\ud800":"x"},"license":{"name":1,"text":"a\nb"}}`))
	f.Add([]byte("{\"gguf_kv\":{\"raw\xff\":\"caf\xe9\"},\"name\":\"caf\xe9\"}"))
	f.Add([]byte(`{"sources":[[{}]],"gguf_kv":[{"a":1}],"license":["x"],"name":{"name":"x"}}`))
	f.Add([]byte(`{"name":"a"} x`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"gguf_kv":{"a":"` + strings.Repeat("x", maxValueBytes+1) + `","b":1e999,"c":1` + strings.Repeat("0", maxNumberBytes) + `,"` + strings.Repeat("k", maxKeyBytes+1) + `":1e999,"d":[1e999],"e":null}}`))
	f.Add([]byte(`{"gguf_kv":{"tokenizer.chat_template":"` + strings.Repeat("x", maxValueBytes+1) + `","heron.context_length":4096,"tern.context\u005flength":1e999}}`))
	f.Add([]byte(`{"gguf_kv":{"a":1e999},"gguf_kv":{"a":1e999,"a":2,"b":"x","b":[]}}`))
	// More keys than a Values holds.
	var many strings.Builder
	many.WriteString(`{"gguf_kv":{"a":1e999,`)
	for n := range maxValues + 8 {
		many.WriteString(`"k` + strconv.Itoa(n) + `":1,`)
	}
	many.WriteString(`"heron.context_length":4096,"tokenizer.chat_template":"x"}}`)
	f.Add([]byte(many.String()))

	f.Fuzz(func(t *testing.T, raw []byte) {
		meta, hasTemplate, err := parseMeta(raw)
		body := bytes.Trim(raw, "\x00 \t\r\n")
		var top map[string]json.RawMessage
		if valid := json.Unmarshal(body, &top) == nil && top != nil; valid != (err == nil) {
			t.Fatalf("parseMeta: %v, encoding/json takes the text as an object: %v", err, valid)
		}
		if err != nil {
			if meta != nil || !errors.Is(err, ErrCorrupt) {
				t.Fatalf("parseMeta = %v, %v, want no meta and ErrCorrupt", meta, err)
			}
			return
		}
		if !bytes.Equal(meta.Raw, body) {
			t.Errorf("Raw is not the text of the section")
		}

		if want := wantText(top["name"], maxNameBytes); meta.Name != want {
			t.Errorf("Name = %q, want %q", meta.Name, want)
		}
		if want := wantLicense(top["license"]); meta.License != want {
			t.Errorf("License = %+v, want %+v", meta.License, want)
		}
		if want := wantSources(top["sources"]); !slices.Equal(meta.Sources, want) {
			t.Errorf("Sources = %+v, want %+v", meta.Sources, want)
		}

		var kv map[string]json.RawMessage
		if json.Unmarshal(top["gguf_kv"], &kv) != nil || kv == nil {
			if meta.KV != nil || meta.KVCut != 0 || hasTemplate {
				t.Fatalf("KV = %v, KVCut = %d, hasTemplate = %v without an object of GGUF keys", meta.KV, meta.KVCut, hasTemplate)
			}
			return
		}
		if want := wantText(kv[templateKey], math.MaxInt) != ""; hasTemplate != want {
			t.Errorf("hasTemplate = %v, want %v", hasTemplate, want)
		}
		// want holds the small values that encoding/json reads. over counts
		// the strings, the numbers and the bools above a limit of one value.
		want, over := make(Values), 0
		for key, value := range kv {
			if len(key) > maxKeyBytes {
				continue
			}
			if v, ok := wantScalar(value); ok {
				want[key] = v
			} else if key != templateKey && value[0] != 'n' && value[0] != '{' && value[0] != '[' {
				over++
			}
		}
		if len(meta.KV) > maxValues || meta.KVCut < 0 {
			t.Fatalf("KV has %d values, KVCut = %d", len(meta.KV), meta.KVCut)
		}
		for key, v := range meta.KV {
			if w, ok := want[key]; !ok || v != w {
				t.Errorf("KV[%q] = %#v, want %#v (there: %v)", key, v, w, ok)
			}
		}
		// The count of the cut values must not be 0 when a value is missing.
		switch {
		case meta.KVCut == 0 && len(meta.KV) != len(want):
			t.Errorf("no value is cut, KV has %d values, want %d", len(meta.KV), len(want))
		case meta.KVCut == 0 && over > 0:
			t.Errorf("no value is cut, encoding/json reads %d values above a limit", over)
		}
		// The reader counts a value when it passes it. When no key is there
		// twice, it must count as encoding/json does: the values above a
		// limit, and the small values that find no room. A template without
		// room does not count.
		if memberCount(top["gguf_kv"]) == len(kv) {
			held := min(len(want), maxValues)
			cut := over + len(want) - held
			_, template := want[templateKey]
			if _, kept := meta.KV[templateKey]; template && !kept {
				cut--
			}
			if meta.KVCut != cut || len(meta.KV) != held {
				t.Errorf("KV has %d values and %d cut, want %d and %d", len(meta.KV), meta.KVCut, held, cut)
			}
		}
		// The context length is the value of a key that says it.
		if n := meta.ContextLength; n != 0 {
			found := false
			for key := range meta.KV {
				held, ok := meta.KV.Int(key)
				found = found || (ok && held == n && strings.HasSuffix(key, lengthSuffix))
			}
			if !found || n < 0 {
				t.Errorf("ContextLength = %d, and no key of KV says so", n)
			}
		}
	})
}

// memberCount returns the number of members that the text of a JSON object
// has. encoding/json keeps the last member of a key, so its map has fewer
// members when a key is there twice. The function returns -1 for a text that
// is not an object.
func memberCount(raw json.RawMessage) int {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return -1
	}
	count := 0
	for dec.More() {
		if _, err := dec.Token(); err != nil {
			return -1
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return -1
		}
		count++
	}
	return count
}

// wantText decodes a JSON string of at most limit bytes with encoding/json.
// It returns "" for any other value.
func wantText(raw json.RawMessage, limit int) string {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil || len(s) > limit {
		return ""
	}
	return s
}

func wantLicense(raw json.RawMessage) License {
	var doc map[string]json.RawMessage
	if len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &doc) == nil {
		return License{Name: wantText(doc["name"], maxLicenseBytes), Text: wantText(doc["text"], maxLicenseBytes)}
	}
	s := wantText(raw, maxLicenseBytes)
	if strings.Contains(s, "\n") {
		return License{Text: s}
	}
	return License{Name: s}
}

func wantSources(raw json.RawMessage) []Source {
	var list []json.RawMessage
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var sources []Source
	for n, entry := range list {
		var doc map[string]json.RawMessage
		if n >= maxSources || len(entry) > maxSourceBytes || entry[0] != '{' || json.Unmarshal(entry, &doc) != nil {
			continue
		}
		src := Source{
			Path:        wantText(doc["path"], math.MaxInt),
			SHA256:      wantText(doc["sha256"], math.MaxInt),
			Fingerprint: wantText(doc["fingerprint_sha256_first_last_64mib_and_size"], math.MaxInt),
		}
		// The size is a whole number that fits in an int64.
		if size, ok := new(big.Int).SetString(string(doc["size"]), 10); ok && size.IsInt64() && !strings.HasPrefix(string(doc["size"]), "+") {
			src.Bytes = max(0, size.Int64())
		}
		if src != (Source{}) || nonZeroSize(doc["size"]) {
			sources = append(sources, src)
		}
	}
	return sources
}

// nonZeroSize reports a size that is a whole number other than 0. Such an
// entry counts even when the size is negative and is stored as 0.
func nonZeroSize(raw json.RawMessage) bool {
	size, ok := new(big.Int).SetString(string(raw), 10)
	return ok && size.IsInt64() && size.Sign() != 0 && !strings.HasPrefix(string(raw), "+")
}

// wantScalar decodes a small scalar with encoding/json and math/big.
func wantScalar(raw json.RawMessage) (any, bool) {
	switch {
	case len(raw) == 0:
		return nil, false
	case raw[0] == '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || len(s) > maxValueBytes {
			return nil, false
		}
		return s, true
	case string(raw) == "true":
		return true, true
	case string(raw) == "false":
		return false, true
	case raw[0] != '-' && (raw[0] < '0' || raw[0] > '9'), len(raw) > maxNumberBytes:
		return nil, false
	}
	if n, ok := new(big.Int).SetString(string(raw), 10); ok {
		switch {
		case n.IsInt64():
			return n.Int64(), true
		case n.IsUint64():
			return n.Uint64(), true
		}
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	return f, err == nil
}
