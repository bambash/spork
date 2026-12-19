package basaltpack

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// A file with the name of a part can belong to another pack. The reader
// reads the header of each later part, and a file with another header is
// not the part.
func TestLaterPartsAreChecked(t *testing.T) {
	pack := testPack{version: 3, parts: 3, sections: []testSection{
		{name: "dense", data: make([]byte, 64), part: 0},
		{name: "meta", data: testMeta(t), part: 1},
		{name: "experts", data: make([]byte, 200), part: 2},
	}}
	files := pack.build()
	le := binary.LittleEndian
	var total int64
	for _, f := range files {
		total += int64(len(f))
	}

	tests := []struct {
		name string
		// change returns the bytes of part 2 of 3, the one with the meta
		// section.
		change      func(part []byte) []byte
		want        Mismatch
		wantPresent bool
	}{
		{"the part of this pack", func(b []byte) []byte { return b }, MismatchNone, true},
		{"a text file", func(b []byte) []byte { return bytes.Repeat([]byte("not a pack. "), 20) }, MismatchNotPack, false},
		{"zero bytes of the right size", func(b []byte) []byte { return make([]byte, len(b)) }, MismatchNotPack, false},
		{"a part of another pack", func(b []byte) []byte { b[40] ^= 0xff; return b }, MismatchPackID, false},
		{"another part of this pack", func(b []byte) []byte { b[24] = 2; return b }, MismatchPartNumber, false},
		{"a part that states another size", func(b []byte) []byte { le.PutUint64(b[16:], uint64(len(b))+1); return b }, MismatchSize, false},
		{"a first part of one file", func(b []byte) []byte { return onePartPack(t).build()[0] }, MismatchPackID, false},
		{"a part that is cut after its header", func(b []byte) []byte { return b[:headerSize] }, MismatchNone, true},
		{"a part that is cut inside its header", func(b []byte) []byte { return b[:headerSize-1] }, MismatchNone, true},
		{"an empty file", func(b []byte) []byte { return nil }, MismatchNone, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := writeParts(t, "Osprey-70B", files)
			part := tt.change(bytes.Clone(files[1]))
			if err := os.WriteFile(paths[1], part, 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := Read(t.Context(), paths[0])
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			p := info.Parts[1]
			if p.Mismatch != tt.want || p.Present != tt.wantPresent || p.Path != paths[1] {
				t.Errorf("part 2 = %+v, want Mismatch %q and Present %v", p, tt.want, tt.wantPresent)
			}
			wantDisk := int64(0)
			if tt.wantPresent {
				wantDisk = int64(len(part))
			}
			if p.DiskBytes != wantDisk {
				t.Errorf("DiskBytes of part 2 = %d, want %d", p.DiskBytes, wantDisk)
			}
			whole := tt.wantPresent && len(part) == len(files[1])
			if info.Complete() != whole {
				t.Errorf("Complete() = %v, want %v", info.Complete(), whole)
			}
			// The meta section is in this part. The reader takes it only
			// from the part of this pack.
			if (info.Meta != nil) != whole {
				t.Errorf("Meta = %v, want it only from the whole part of this pack", info.Meta)
			}
			if want := int64(len(files[0])+len(files[2])) + wantDisk; info.DiskBytes != want || info.StatedBytes != total {
				t.Errorf("DiskBytes, StatedBytes = %d, %d, want %d, %d", info.DiskBytes, info.StatedBytes, want, total)
			}
			if p := info.Parts[2]; !p.Present || p.Mismatch != MismatchNone {
				t.Errorf("part 3 = %+v, want present", p)
			}
		})
	}
}

func TestChatTemplateOrigin(t *testing.T) {
	template := testSection{name: "tokenizer/chat_template.jinja", data: []byte("{{ messages }}")}
	withTemplate := testSection{name: "meta", data: testMeta(t)}
	without := testSection{name: "meta", data: []byte(`{"name":"Heron","gguf_kv":{"general.architecture":"heron"}}`)}
	dense := testSection{name: "dense", data: make([]byte, 32)}
	later := func(s testSection) testSection { s.part = 1; return s }

	tests := []struct {
		name       string
		pack       testPack
		cut        int // bytes to cut from the end of the first part
		want       bool
		wantOrigin Origin
	}{
		{"a template section", testPack{version: 3, sections: []testSection{template, dense}}, 0, true, OriginHeader},
		{"a template section before the meta section", testPack{version: 3, sections: []testSection{template, without}}, 0, true, OriginHeader},
		{"a template section after the meta section", testPack{version: 3, sections: []testSection{without, template}}, 0, true, OriginHeader},
		{"no template section and no meta section", testPack{version: 3, sections: []testSection{dense}}, 0, false, OriginHeader},
		{"no sections", testPack{version: 2}, 0, false, OriginHeader},
		{"a template in the meta section", testPack{version: 3, sections: []testSection{withTemplate, dense}}, 0, true, OriginMetadata},
		{"a meta section without a template", testPack{version: 3, sections: []testSection{without, dense}}, 0, false, OriginMetadata},
		{"a meta section that is cut off", testPack{version: 3, sections: []testSection{dense, withTemplate}}, 10, false, OriginUnknown},
		{"a template section, the meta section is cut off", testPack{version: 3, sections: []testSection{template, withTemplate}}, 10, true, OriginHeader},
		{"a meta section in a part that Parse cannot see", testPack{version: 3, parts: 2, sections: []testSection{dense, later(withTemplate)}}, 0, false, OriginUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := tt.pack.build()[0]
			info, err := parseBytes(data[:len(data)-tt.cut], "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if info.HasChatTemplate != tt.want || info.ChatTemplateOrigin != tt.wantOrigin {
				t.Errorf("HasChatTemplate = %v (%s), want %v (%s)", info.HasChatTemplate, info.ChatTemplateOrigin, tt.want, tt.wantOrigin)
			}
		})
	}

	// Read sees the later part and settles the question.
	paths := writeParts(t, "Heron-12B", tests[len(tests)-1].pack.build())
	info, err := Read(t.Context(), paths[0])
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !info.HasChatTemplate || info.ChatTemplateOrigin != OriginMetadata {
		t.Errorf("Read: HasChatTemplate = %v (%s), want true (metadata)", info.HasChatTemplate, info.ChatTemplateOrigin)
	}
}

func TestDiskBytesAndStatedBytes(t *testing.T) {
	data := onePartPack(t).build()[0]
	for _, cut := range []int{0, 1, 100} {
		info, err := parseBytes(data[:len(data)-cut], "")
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if info.StatedBytes != int64(len(data)) || info.DiskBytes != int64(len(data)-cut) || info.Complete() != (cut == 0) {
			t.Errorf("cut of %d: StatedBytes, DiskBytes, Complete = %d, %d, %v", cut, info.StatedBytes, info.DiskBytes, info.Complete())
		}
	}
}

func TestInfoEncodesAsJSON(t *testing.T) {
	packs := map[string]testPack{
		"one part":    onePartPack(t),
		"three parts": threePartPack(t),
		"no sections": {version: 2},
		// A string of the meta section need not be UTF-8.
		"odd meta": {version: 3, sections: []testSection{{name: "meta", data: []byte("{\"name\":\"caf\xe9\",\"gguf_kv\":{\"general.name\":\"caf\xe9\",\"a\xff\":1e300,\"general.seed\":18446744073709551615,\"b\":1e999}}")}}},
	}
	for name, pack := range packs {
		data := pack.build()[0]
		info, err := parseBytes(data, "Tern-9B-NVFP4.basalt")
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		text, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("%s: the Info does not encode as JSON: %v", name, err)
		}
		var back struct {
			StatedBytes int64
			Quant       string
			Parts       []Part
			Meta        *struct {
				KV    map[string]any
				KVCut int
			}
		}
		if err := json.Unmarshal(text, &back); err != nil {
			t.Fatalf("%s: the JSON of the Info does not decode: %v", name, err)
		}
		if back.StatedBytes != info.StatedBytes || back.Quant != "NVFP4" || len(back.Parts) != len(info.Parts) {
			t.Errorf("%s: the JSON of the Info gives %+v", name, back)
		}
		if (back.Meta == nil) != (info.Meta == nil) {
			t.Fatalf("%s: the JSON of the Info has a meta section: %v, the Info has one: %v", name, back.Meta != nil, info.Meta != nil)
		}
		if info.Meta != nil && (len(back.Meta.KV) != len(info.Meta.KV) || back.Meta.KVCut != info.Meta.KVCut) {
			t.Errorf("%s: the JSON of the Info gives %d values and %d cut, want %d and %d", name, len(back.Meta.KV), back.Meta.KVCut, len(info.Meta.KV), info.Meta.KVCut)
		}
		if name == "odd meta" && (info.Meta.KVCut != 1 || len(info.Meta.KV) != 3) {
			t.Errorf("%s: KV = %v, KVCut = %d, want three values and one cut", name, info.Meta.KV, info.Meta.KVCut)
		}
	}
}

// cancelAfter is a reader that ends a context after a number of reads.
type cancelAfter struct {
	r      *bytes.Reader
	reads  int
	cancel context.CancelFunc
}

func (c *cancelAfter) ReadAt(p []byte, off int64) (int, error) {
	if c.reads--; c.reads < 0 {
		c.cancel()
	}
	return c.r.ReadAt(p, off)
}

func TestParseStopsWhenTheContextEnds(t *testing.T) {
	// A meta section of several chunks.
	meta := mustJSON(t, map[string]any{"name": "Heron", "notes": string(make([]byte, 3*metaChunk))})
	data := testPack{version: 3, sections: []testSection{{name: "meta", data: meta}}}.build()[0]

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Parse(ctx, bytes.NewReader(data), int64(len(data)), ""); !errors.Is(err, context.Canceled) {
		t.Errorf("Parse with a context that ended: error = %v, want context.Canceled", err)
	}

	// The context ends between two reads of the meta section.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	reader := &cancelAfter{r: bytes.NewReader(data), reads: 2, cancel: cancel}
	_, err := Parse(ctx, reader, int64(len(data)), "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Parse with a context that ends in the read: error = %v, want context.Canceled", err)
	}
	for _, kind := range []error{ErrNotPack, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt, ErrNotFirstPart} {
		if errors.Is(err, kind) {
			t.Errorf("the error %q of a context has the kind %q", err, kind)
		}
	}

	// A pack without a meta section has nothing long to read. A context
	// that ended still stops the read.
	small := testPack{version: 3}.build()[0]
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	if _, err := Parse(ctx, bytes.NewReader(small), int64(len(small)), ""); !errors.Is(err, context.Canceled) {
		t.Errorf("Parse of a small pack with a context that ended: error = %v, want context.Canceled", err)
	}
}

func TestReadStopsWhenTheContextEnds(t *testing.T) {
	paths := writeParts(t, "Osprey-70B", threePartPack(t).build())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, paths[0]); !errors.Is(err, context.Canceled) {
		t.Errorf("Read with a context that ended: error = %v, want context.Canceled", err)
	}
}

// ctxAfter is a context that ends after a number of checks, so a test can
// end it between two steps of a read.
type ctxAfter struct {
	context.Context
	checks int
}

func (c *ctxAfter) Err() error {
	if c.checks--; c.checks < 0 {
		return context.Canceled
	}
	return nil
}

func TestReadChecksTheContextBetweenTheParts(t *testing.T) {
	paths := writeParts(t, "Osprey-70B", threePartPack(t).build())
	// Find how many checks a whole read makes, then end the context at
	// each of them.
	whole := &ctxAfter{Context: t.Context(), checks: 1 << 20}
	if _, err := Read(whole, paths[0]); err != nil {
		t.Fatalf("Read: %v", err)
	}
	checks := 1<<20 - whole.checks
	if checks < 4 {
		t.Fatalf("Read checked the context %d times, want one check at the start, one for each later part and one for the meta section", checks)
	}
	for n := range checks {
		if _, err := Read(&ctxAfter{Context: t.Context(), checks: n}, paths[0]); !errors.Is(err, context.Canceled) {
			t.Errorf("the context ends at check %d of %d: error = %v, want context.Canceled", n+1, checks, err)
		}
	}
}
