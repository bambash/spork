package basaltpack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func parseBytes(data []byte, name string) (*Info, error) {
	return Parse(context.Background(), bytes.NewReader(data), int64(len(data)), name)
}

func TestParseOnePartPack(t *testing.T) {
	pack := onePartPack(t)
	data := pack.build()[0]
	info, err := parseBytes(data, "Tern-9B-NVFP4.basalt")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if info.Version != 3 {
		t.Errorf("Version = %d, want 3", info.Version)
	}
	if info.PackID != ([32]byte{}) {
		t.Errorf("PackID = %x, want zero for a one-file pack", info.PackID)
	}
	if info.StatedBytes != int64(len(data)) {
		t.Errorf("StatedBytes = %d, want %d", info.StatedBytes, len(data))
	}
	wantPart := Part{Index: 0, StatedBytes: int64(len(data)), Present: true, DiskBytes: int64(len(data))}
	if len(info.Parts) != 1 || info.Parts[0] != wantPart {
		t.Errorf("Parts = %+v, want [%+v]", info.Parts, wantPart)
	}
	if !info.Complete() {
		t.Error("Complete() = false, want true")
	}

	if len(info.Sections) != len(pack.sections) {
		t.Fatalf("got %d sections, want %d", len(info.Sections), len(pack.sections))
	}
	for i, want := range pack.sections {
		got := info.Sections[i]
		if got.Name != want.name || got.Part != 0 || got.Bytes != int64(len(want.data)) {
			t.Errorf("section %d = %+v, want name %q and %d bytes in part 0", i, got, want.name, len(want.data))
		}
		if got.SHA256 != sha256.Sum256(want.data) {
			t.Errorf("section %q: SHA256 is not the hash in the table", want.name)
		}
		if end := got.Offset + got.Bytes; !bytes.Equal(data[got.Offset:end], want.data) {
			t.Errorf("section %q: offset %d does not point at its data", want.name, got.Offset)
		}
	}
	if s, ok := info.Section("dense"); !ok || s.Bytes != 96 {
		t.Errorf("Section(dense) = %+v, %v", s, ok)
	}
	if _, ok := info.Section("experts"); ok {
		t.Error("Section(experts) found a section that the pack does not have")
	}

	if !info.HasVision {
		t.Error("HasVision = false, want true")
	}
	if !info.HasChatTemplate {
		t.Error("HasChatTemplate = false, want true")
	}
	if want := []Drafter{DrafterMTP, DrafterDFlash2}; !slices.Equal(info.Drafters, want) {
		t.Errorf("Drafters = %v, want %v", info.Drafters, want)
	}
	if info.Quant != "NVFP4" || info.QuantOrigin != OriginFileName {
		t.Errorf("Quant = %q (%s), want NVFP4 (file name)", info.Quant, info.QuantOrigin)
	}

	m := info.Meta
	if m == nil {
		t.Fatal("Meta is nil")
	}
	if m.Name != "Tern-9B" || m.Architecture != "tern" || m.SourceName != "Tern 9B" {
		t.Errorf("Name, Architecture, SourceName = %q, %q, %q", m.Name, m.Architecture, m.SourceName)
	}
	if m.ContextLength != 65536 {
		t.Errorf("ContextLength = %d, want 65536", m.ContextLength)
	}
	s := m.Sampling
	if s.Temperature == nil || *s.Temperature != 0.7 || s.TopP == nil || *s.TopP != 0.9 ||
		s.TopK == nil || *s.TopK != 40 || s.MinP == nil || *s.MinP != 0.05 {
		t.Errorf("Sampling = %+v, want 0.7, 0.9, 40, 0.05", s)
	}
	if want := (License{Name: "Apache License 2.0", Text: "Apache License\nVersion 2.0"}); m.License != want {
		t.Errorf("License = %+v, want %+v", m.License, want)
	}
	wantSources := []Source{
		{Path: "tern-9b-bf16.gguf", Bytes: 18_500_000_000, Fingerprint: "5f1e"},
		{Path: "hf/config.json", Bytes: 812, SHA256: "c0de"},
	}
	if !slices.Equal(m.Sources, wantSources) {
		t.Errorf("Sources = %+v, want %+v", m.Sources, wantSources)
	}
	if !bytes.Equal(m.Raw, testMeta(t)) {
		t.Error("Raw is not the meta section of the pack")
	}
}

func TestParsePackWithoutDerivedFacts(t *testing.T) {
	pack := testPack{version: 3, sections: []testSection{{name: "dense", data: make([]byte, 32)}}}
	info, err := parseBytes(pack.build()[0], "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.HasVision || info.HasChatTemplate || len(info.Drafters) != 0 {
		t.Errorf("HasVision, HasChatTemplate, Drafters = %v, %v, %v, want none", info.HasVision, info.HasChatTemplate, info.Drafters)
	}
	if info.Quant != "" || info.QuantOrigin != OriginUnknown {
		t.Errorf("Quant = %q (%s), want empty (unknown)", info.Quant, info.QuantOrigin)
	}
	if info.Meta != nil {
		t.Errorf("Meta = %+v, want nil for a pack with no meta section", info.Meta)
	}
}

func TestDrafterKinds(t *testing.T) {
	tests := []struct {
		section string
		want    []Drafter
	}{
		{"mtp/dense", []Drafter{DrafterMTP}},
		{"mtp/experts.layout", []Drafter{DrafterMTP}},
		{"dflash2", []Drafter{DrafterDFlash2}},
		{"dmtp", []Drafter{DrafterDMTP}},
		{"dfly", []Drafter{DrafterDFly}},
		{"dspark/gguf", []Drafter{DrafterDSpark}},
		{"mtp", nil},
		{"dspark", nil},
		{"vision/mmproj", nil},
	}
	for _, tt := range tests {
		t.Run(tt.section, func(t *testing.T) {
			pack := testPack{version: 3, sections: []testSection{{name: tt.section, data: []byte("x")}}}
			info, err := parseBytes(pack.build()[0], "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !slices.Equal(info.Drafters, tt.want) {
				t.Errorf("Drafters = %v, want %v", info.Drafters, tt.want)
			}
		})
	}
}

func TestChatTemplateFromMeta(t *testing.T) {
	// A pack made from a GGUF file keeps the template among the GGUF keys
	// and has no template section.
	pack := testPack{version: 3, sections: []testSection{{name: "meta", data: testMeta(t)}}}
	info, err := parseBytes(pack.build()[0], "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !info.HasChatTemplate {
		t.Error("HasChatTemplate = false, want true from tokenizer.chat_template")
	}
}

func TestParseVersion2IgnoresPartFields(t *testing.T) {
	pack := onePartPack(t)
	pack.version = 2
	data := pack.build()[0]
	// Version 2 keeps these bytes in reserve. A reader must not take them
	// for part fields.
	data[24], data[25] = 7, 9
	copy(data[32:headerSize], bytes.Repeat([]byte{0xEE}, 32))
	for i := range pack.sections {
		sectionEntry(data, i)[112] = 5
	}

	info, err := parseBytes(data, "Tern-9B-MXFP8.basalt")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Version != 2 {
		t.Errorf("Version = %d, want 2", info.Version)
	}
	if len(info.Parts) != 1 || info.PackID != ([32]byte{}) {
		t.Errorf("Parts = %+v, PackID = %x, want one part and a zero ID", info.Parts, info.PackID)
	}
	for _, s := range info.Sections {
		if s.Part != 0 {
			t.Errorf("section %q is in part %d, want 0", s.Name, s.Part)
		}
	}
	if info.Meta == nil || info.Meta.Name != "Tern-9B" {
		t.Errorf("Meta = %+v, want the name Tern-9B", info.Meta)
	}
}

func TestReadOnePartPack(t *testing.T) {
	files := onePartPack(t).build()
	paths := writeParts(t, "Tern-9B-NVFP4", files)
	info, err := Read(t.Context(), paths[0])
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := Part{Index: 0, StatedBytes: int64(len(files[0])), Path: paths[0], Present: true, DiskBytes: int64(len(files[0]))}
	if len(info.Parts) != 1 || info.Parts[0] != want {
		t.Errorf("Parts = %+v, want [%+v]", info.Parts, want)
	}
	if !info.Complete() || info.Quant != "NVFP4" || info.Meta == nil {
		t.Errorf("Complete = %v, Quant = %q, Meta = %v", info.Complete(), info.Quant, info.Meta)
	}
}

func TestReadPackInParts(t *testing.T) {
	files := threePartPack(t).build()
	var total int64
	for _, f := range files {
		total += int64(len(f))
	}

	t.Run("complete", func(t *testing.T) {
		paths := writeParts(t, "Osprey-70B-UD-IQ1_M", files)
		info, err := Read(t.Context(), paths[0])
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.PackID != testPackID {
			t.Errorf("PackID = %x, want %x", info.PackID, testPackID)
		}
		if info.StatedBytes != total {
			t.Errorf("StatedBytes = %d, want %d", info.StatedBytes, total)
		}
		if len(info.Parts) != 3 {
			t.Fatalf("got %d parts, want 3", len(info.Parts))
		}
		for n, p := range info.Parts {
			want := Part{Index: n, StatedBytes: int64(len(files[n])), PackID: testPackID, Path: paths[n], Present: true, DiskBytes: int64(len(files[n]))}
			if p != want {
				t.Errorf("part %d = %+v, want %+v", n, p, want)
			}
		}
		if !info.Complete() {
			t.Error("Complete() = false, want true")
		}
		if s, ok := info.Section("dspark/gguf"); !ok || s.Part != 2 || s.Offset != headerSize || s.Bytes != 120 {
			t.Errorf("Section(dspark/gguf) = %+v, %v, want part 2 at offset %d", s, ok, headerSize)
		}
		if want := []Drafter{DrafterDSpark}; !slices.Equal(info.Drafters, want) {
			t.Errorf("Drafters = %v, want %v", info.Drafters, want)
		}
		// The part number is not part of the quantisation.
		if info.Quant != "UD-IQ1_M" {
			t.Errorf("Quant = %q, want UD-IQ1_M", info.Quant)
		}
	})

	t.Run("a part is missing", func(t *testing.T) {
		paths := writeParts(t, "Osprey-70B", files)
		if err := os.Remove(paths[1]); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), paths[0])
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if p := info.Parts[1]; p.Present || p.DiskBytes != 0 || p.Path != paths[1] {
			t.Errorf("part 1 = %+v, want not present at %s", p, paths[1])
		}
		if !info.Parts[2].Present {
			t.Error("part 2 is reported as not present")
		}
		if info.Complete() {
			t.Error("Complete() = true with a missing part")
		}
		if info.StatedBytes != total {
			t.Errorf("StatedBytes = %d, want the stated total %d", info.StatedBytes, total)
		}
	})

	t.Run("a part has the wrong size", func(t *testing.T) {
		paths := writeParts(t, "Osprey-70B", files)
		if err := os.WriteFile(paths[2], files[2][:len(files[2])-1], 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), paths[0])
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		p := info.Parts[2]
		if !p.Present || p.DiskBytes != p.StatedBytes-1 {
			t.Errorf("part 2 = %+v, want present and one byte short", p)
		}
		if info.Complete() {
			t.Error("Complete() = true with a short part")
		}
	})

	t.Run("a part is a folder", func(t *testing.T) {
		paths := writeParts(t, "Osprey-70B", files)
		if err := os.Remove(paths[1]); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(paths[1], 0o700); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), paths[0])
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if info.Parts[1].Present || info.Complete() {
			t.Errorf("part 1 = %+v, want not present", info.Parts[1])
		}
	})

	t.Run("the first part has another name", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "Osprey-70B.basalt")
		if err := os.WriteFile(path, files[0], 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := Read(t.Context(), path)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		for _, p := range info.Parts[1:] {
			if p.Path != "" || p.Present {
				t.Errorf("part %d = %+v, want no path", p.Index, p)
			}
		}
		if info.Complete() {
			t.Error("Complete() = true when the other parts cannot be found")
		}
	})
}

func TestParseSeesOnlyTheFirstPart(t *testing.T) {
	files := threePartPack(t).build()
	info, err := parseBytes(files[0], "Osprey-70B-01.basalt")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !info.Parts[0].Present || info.Parts[1].Present || info.Parts[2].Present {
		t.Errorf("Parts = %+v, want only the first present", info.Parts)
	}
	if info.Complete() {
		t.Error("Complete() = true for one part of three")
	}
}

func TestMetaInALaterPart(t *testing.T) {
	pack := testPack{version: 3, parts: 2, sections: []testSection{
		{name: "dense", data: make([]byte, 64), part: 0},
		{name: "meta", data: testMeta(t), part: 1},
	}}
	files := pack.build()

	info, err := parseBytes(files[0], "Heron-12B-01.basalt")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Meta != nil {
		t.Error("Parse returned a meta section that is not in its input")
	}

	paths := writeParts(t, "Heron-12B", files)
	info, err = Read(t.Context(), paths[0])
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if info.Meta == nil || info.Meta.Name != "Tern-9B" {
		t.Errorf("Meta = %+v, want the meta section of part 2", info.Meta)
	}

	// A part that is cut before the end of the meta section is a pack that
	// is not complete, and not an error.
	if err := os.WriteFile(paths[1], files[1][:len(files[1])-10], 0o600); err != nil {
		t.Fatal(err)
	}
	info, err = Read(t.Context(), paths[0])
	if err != nil {
		t.Fatalf("Read with a short part 2: %v", err)
	}
	if info.Meta != nil || info.Complete() || !info.Parts[1].Present || info.Parts[1].DiskBytes != info.Parts[1].StatedBytes-10 {
		t.Errorf("Meta = %v, Complete = %v, Parts[1] = %+v, want no meta and a short part", info.Meta, info.Complete(), info.Parts[1])
	}

	// Without the part, the pack is incomplete and has no meta facts.
	if err := os.Remove(paths[1]); err != nil {
		t.Fatal(err)
	}
	info, err = Read(t.Context(), paths[0])
	if err != nil {
		t.Fatalf("Read without part 2: %v", err)
	}
	if info.Meta != nil || info.Complete() {
		t.Errorf("Meta = %v, Complete = %v, want nil and false", info.Meta, info.Complete())
	}
}

func TestLaterPartIsRefused(t *testing.T) {
	files := threePartPack(t).build()
	paths := writeParts(t, "Osprey-70B", files)
	for n := 1; n < len(files); n++ {
		if _, err := parseBytes(files[n], filepath.Base(paths[n])); !errors.Is(err, ErrNotFirstPart) {
			t.Errorf("Parse(part %d): error = %v, want ErrNotFirstPart", n, err)
		}
		if _, err := Read(t.Context(), paths[n]); !errors.Is(err, ErrNotFirstPart) {
			t.Errorf("Read(part %d): error = %v, want ErrNotFirstPart", n, err)
		}
	}
}

func TestReadRefusesWhatIsNotAFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(t.Context(), dir); !errors.Is(err, ErrNotPack) {
		t.Errorf("Read(folder): error = %v, want ErrNotPack", err)
	}
	if _, err := Read(t.Context(), filepath.Join(dir, "none.basalt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read(missing file): error = %v, want fs.ErrNotExist", err)
	}
}

// damage returns a copy of the first part of a valid pack after f changed it.
func damage(t *testing.T, pack testPack, f func(b []byte)) []byte {
	t.Helper()
	data := bytes.Clone(pack.build()[0])
	f(data)
	return data
}

func TestParseErrors(t *testing.T) {
	le := binary.LittleEndian
	one := onePartPack(t)
	three := threePartPack(t)
	metaEntry := func(b []byte) []byte { return sectionEntry(b, 0) }

	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrTruncated},
		{"cut inside the magic", []byte("BASA"), ErrTruncated},
		{"short and not a pack", []byte("GGUF"), ErrNotPack},
		{"another magic", damage(t, one, func(b []byte) { copy(b, "GGUF\x03\x00\x00\x00") }), ErrNotPack},
		{"magic in another case", damage(t, one, func(b []byte) { copy(b, "basaltmf") }), ErrNotPack},
		{"cut inside the header", one.build()[0][:headerSize-1], ErrTruncated},
		{"version 0", damage(t, one, func(b []byte) { le.PutUint32(b[8:], 0) }), ErrUnsupportedVersion},
		{"version 1", damage(t, one, func(b []byte) { le.PutUint32(b[8:], 1) }), ErrUnsupportedVersion},
		{"version 4", damage(t, one, func(b []byte) { le.PutUint32(b[8:], 4) }), ErrUnsupportedVersion},
		{"version 3 in big-endian", damage(t, one, func(b []byte) { binary.BigEndian.PutUint32(b[8:], 3) }), ErrUnsupportedVersion},
		{"one section too many", damage(t, one, func(b []byte) { le.PutUint32(b[12:], MaxSections+1) }), ErrCorrupt},
		{"huge section count", damage(t, one, func(b []byte) { le.PutUint32(b[12:], math.MaxUint32) }), ErrCorrupt},
		{"more sections than the file holds", damage(t, one, func(b []byte) { le.PutUint32(b[12:], 100) }), ErrTruncated},
		{"one part too many", damage(t, one, func(b []byte) { b[25] = MaxParts }), ErrCorrupt},
		{"part index above the count", damage(t, three, func(b []byte) { b[24] = 3 }), ErrCorrupt},
		{"more parts than the file holds", damage(t, one, func(b []byte) { b[25] = 98 }), ErrTruncated},
		{"file size above the signed range", damage(t, one, func(b []byte) { le.PutUint64(b[16:], math.MaxUint64) }), ErrCorrupt},
		{"file size inside the tables", damage(t, one, func(b []byte) { le.PutUint64(b[16:], headerSize) }), ErrCorrupt},
		{"part size above the signed range", damage(t, three, func(b []byte) { putPart(b, 4, 1, 1<<63, testPackID) }), ErrCorrupt},
		{"part sizes overflow the total", damage(t, three, func(b []byte) {
			putPart(b, 4, 1, math.MaxInt64, testPackID)
			putPart(b, 4, 2, math.MaxInt64, testPackID)
		}), ErrCorrupt},
		{"section offset outside the part", damage(t, one, func(b []byte) { le.PutUint64(sectionEntry(b, 3)[64:], uint64(len(b))+1) }), ErrCorrupt},
		{"section size outside the part", damage(t, one, func(b []byte) { le.PutUint64(sectionEntry(b, 3)[72:], uint64(len(b))) }), ErrCorrupt},
		{"section offset and size overflow", damage(t, one, func(b []byte) {
			le.PutUint64(sectionEntry(b, 3)[64:], math.MaxUint64)
			le.PutUint64(sectionEntry(b, 3)[72:], 2)
		}), ErrCorrupt},
		{"section inside the header", damage(t, one, func(b []byte) { le.PutUint64(sectionEntry(b, 3)[64:], 8) }), ErrCorrupt},
		{"section in a part that the pack does not have", damage(t, three, func(b []byte) { sectionEntry(b, 1)[112] = 3 }), ErrCorrupt},
		{"section outside a later part", damage(t, three, func(b []byte) { le.PutUint64(sectionEntry(b, 2)[72:], 1<<40) }), ErrCorrupt},
		{"meta section above the limit", damage(t, one, func(b []byte) {
			le.PutUint64(b[16:], 1<<40)
			le.PutUint64(metaEntry(b)[72:], maxMetaBytes+1)
		}), ErrCorrupt},
		{"meta section is not JSON", testPack{version: 3, sections: []testSection{{name: "meta", data: []byte("{not json}")}}}.build()[0], ErrCorrupt},
		{"meta section is a JSON list", testPack{version: 3, sections: []testSection{{name: "meta", data: []byte(`["a"]`)}}}.build()[0], ErrCorrupt},
		{"meta section is empty", testPack{version: 3, sections: []testSection{{name: "meta"}}}.build()[0], ErrCorrupt},
		{"meta section is cut", testPack{version: 3, sections: []testSection{{name: "meta", data: []byte(`{"name":"Tern`)}}}.build()[0], ErrCorrupt},
	}
	kinds := []error{ErrNotPack, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt, ErrNotFirstPart}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := parseBytes(tt.data, "Tern-9B-NVFP4.basalt")
			if err == nil {
				t.Fatalf("Parse returned %+v, want an error", info)
			}
			for _, kind := range kinds {
				if got, want := errors.Is(err, kind), errors.Is(kind, tt.want); got != want {
					t.Errorf("errors.Is(%q, %q) = %v, want %v", err, kind, got, want)
				}
			}
		})
	}
}

// Every cut of a valid pack is either an error that says so, or a pack that
// reports the missing bytes. No cut may look like a complete pack.
func TestParseEveryTruncation(t *testing.T) {
	pack := onePartPack(t)
	data := pack.build()[0]
	full, err := parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	meta, _ := full.Section("meta")
	metaEnd := int(meta.Offset + meta.Bytes)
	tableEnd := headerSize + len(full.Sections)*sectionEntrySize

	for n := range len(data) {
		info, err := parseBytes(data[:n], "")
		if n < tableEnd {
			// Without the tables, nothing is known about the pack.
			if !errors.Is(err, ErrTruncated) {
				t.Fatalf("cut at %d of %d: error = %v, want ErrTruncated", n, len(data), err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("cut at %d of %d, after the tables: %v", n, len(data), err)
		}
		if info.Complete() || info.Parts[0].DiskBytes != int64(n) || info.StatedBytes != int64(len(data)) {
			t.Fatalf("cut at %d of %d: Parts = %+v, want an incomplete pack", n, len(data), info.Parts)
		}
		// The facts of the meta section are known when the cut is after it.
		if (info.Meta != nil) != (n >= metaEnd) {
			t.Fatalf("cut at %d of %d: Meta = %v, the meta section ends at %d", n, len(data), info.Meta, metaEnd)
		}
		if len(info.Sections) != len(full.Sections) || info.HasVision != full.HasVision {
			t.Fatalf("cut at %d of %d: the facts of the tables changed", n, len(data))
		}
	}
}

// A hostile header can state a meta section far past the end of the file.
// The reader does not allocate for it.
func TestMetaSectionPastTheEndOfTheFile(t *testing.T) {
	le := binary.LittleEndian
	data := damage(t, onePartPack(t), func(b []byte) {
		le.PutUint64(b[16:], 1<<40)
		// The meta section is the first entry of the table.
		le.PutUint64(sectionEntry(b, 0)[72:], maxMetaBytes)
	})
	var info *Info
	var err error
	got := allocated(func() { info, err = parseBytes(data, "") })
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Meta != nil || info.Complete() || info.StatedBytes != 1<<40 {
		t.Errorf("Meta = %v, Complete = %v, StatedBytes = %d, want no meta and an incomplete pack", info.Meta, info.Complete(), info.StatedBytes)
	}
	if limit := uint64(1 << 20); got > limit {
		t.Errorf("Parse allocated %d bytes, want at most %d", got, limit)
	}
}

func TestParseLongerFileIsNotComplete(t *testing.T) {
	data := slices.Concat(onePartPack(t).build()[0], []byte("trailing bytes"))
	info, err := parseBytes(data, "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Complete() {
		t.Error("Complete() = true for a file that is longer than the pack states")
	}
}

func TestParseInputShorterThanItsSize(t *testing.T) {
	data := onePartPack(t).build()[0]
	for _, have := range []int{0, 40, headerSize, len(data) - 1} {
		_, err := Parse(t.Context(), bytes.NewReader(data[:have]), int64(len(data)), "")
		if !errors.Is(err, ErrTruncated) {
			t.Errorf("input of %d bytes with a stated size of %d: error = %v, want ErrTruncated", have, len(data), err)
		}
	}
	if _, err := Parse(t.Context(), bytes.NewReader(data), -1, ""); !errors.Is(err, ErrTruncated) {
		t.Errorf("negative size: error = %v, want ErrTruncated", err)
	}
}

// failingReader fails every read after the first limit bytes.
type failingReader struct {
	data  []byte
	limit int64
	err   error
}

func (r failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > r.limit {
		return 0, r.err
	}
	return copy(p, r.data[off:]), nil
}

func TestParseReturnsTheReadError(t *testing.T) {
	// The meta section lies after the header region, so the reader needs a
	// second read for it. The first limit fails the header read, the second
	// fails the meta read.
	pack := testPack{version: 3, sections: []testSection{
		{name: "dense", data: make([]byte, headerRegion)},
		{name: "meta", data: testMeta(t)},
	}}
	data := pack.build()[0]
	failure := errors.New("the disk went away")
	for _, limit := range []int64{0, headerRegion} {
		_, err := Parse(t.Context(), failingReader{data: data, limit: limit, err: failure}, int64(len(data)), "")
		if !errors.Is(err, failure) {
			t.Errorf("reads fail after %d bytes: error = %v, want the read error", limit, err)
		}
		for _, kind := range []error{ErrNotPack, ErrUnsupportedVersion, ErrTruncated, ErrCorrupt} {
			if errors.Is(err, kind) {
				t.Errorf("reads fail after %d bytes: the read error is reported as %q", limit, kind)
			}
		}
	}
}

// countingReader records how much of the input the reader asked for.
type countingReader struct {
	r     io.ReaderAt
	bytes int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes += int64(n)
	return n, err
}

func TestParseReadsOnlyTheHeaderAndTheMeta(t *testing.T) {
	// A pack with a large section after the header region, as a real pack
	// has. The reader must not touch it.
	pack := onePartPack(t)
	pack.sections = append(pack.sections, testSection{name: "experts", data: make([]byte, 4<<20)})
	data := pack.build()[0]
	counter := &countingReader{r: bytes.NewReader(data)}
	if _, err := Parse(t.Context(), counter, int64(len(data)), ""); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if limit := int64(headerRegion + len(testMeta(t))); counter.bytes > limit {
		t.Errorf("Parse read %d bytes, want at most %d", counter.bytes, limit)
	}
}

func TestHostileSizesDoNotAllocate(t *testing.T) {
	le := binary.LittleEndian
	one := onePartPack(t)
	inputs := map[string][]byte{
		"huge section count": damage(t, one, func(b []byte) { le.PutUint32(b[12:], math.MaxUint32) }),
		"huge meta section": damage(t, one, func(b []byte) {
			le.PutUint64(b[16:], math.MaxInt64)
			le.PutUint64(sectionEntry(b, 0)[72:], 1<<62)
		}),
	}
	const limit = 1 << 20
	for name, data := range inputs {
		t.Run(name, func(t *testing.T) {
			var err error
			got := allocated(func() { _, err = parseBytes(data, "") })
			if err == nil {
				t.Fatal("Parse accepted the input")
			}
			if got > limit {
				t.Errorf("Parse allocated %d bytes, want at most %d", got, limit)
			}
		})
	}
}
