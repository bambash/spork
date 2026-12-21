package prep

import (
	"crypto/sha256"
	"encoding/binary"
	"os"
	"testing"
)

// testSection is one section of a test pack.
type testSection struct {
	Name string
	Data []byte
}

// packOpts changes a test pack in one way, for a test of the verification.
type packOpts struct {
	// BadHashSection is the section whose stated hash is wrong.
	BadHashSection string
	// ZeroHashSection is the section whose stated hash is all zero.
	ZeroHashSection string
	// Truncate cuts the file to this many bytes. The header keeps the full size.
	Truncate int64
	// NoMeta leaves out the meta section.
	NoMeta bool
}

// firstSection is where the sections of a test pack start.
const firstSection = 64 << 10

// writePackFile writes a version 2 pack with the sections. It is the layout of
// internal/models/basaltpack: a 64-byte header, 128-byte section entries, and
// sections that start at 64 KiB and are aligned to 4 KiB.
func writePackFile(path string, sections []testSection, opts packOpts) error {
	if !opts.NoMeta {
		sections = append([]testSection{{Name: "meta", Data: []byte(`{"name":"Example"}`)}}, sections...)
	}
	le := binary.LittleEndian
	offsets := make([]int64, len(sections))
	sums := make([][32]byte, len(sections))
	off := int64(firstSection)
	for i, s := range sections {
		offsets[i] = off
		sums[i] = sha256.Sum256(s.Data)
		switch s.Name {
		case opts.BadHashSection:
			sums[i][0] ^= 0xff
		case opts.ZeroHashSection:
			sums[i] = [32]byte{}
		}
		off += (int64(len(s.Data)) + 4095) &^ 4095
	}
	buf := make([]byte, off)
	copy(buf, "BASALTMF")
	le.PutUint32(buf[8:], 2)
	le.PutUint32(buf[12:], uint32(len(sections)))
	le.PutUint64(buf[16:], uint64(off))
	for i, s := range sections {
		base := headerSize + i*sectionEntrySize
		copy(buf[base:base+sectionNameSize], s.Name)
		le.PutUint64(buf[base+64:], uint64(offsets[i]))
		le.PutUint64(buf[base+72:], uint64(len(s.Data)))
		copy(buf[base+80:base+112], sums[i][:])
		copy(buf[offsets[i]:], s.Data)
	}
	data := buf
	if opts.Truncate > 0 && opts.Truncate < int64(len(buf)) {
		data = buf[:opts.Truncate]
	}
	return os.WriteFile(path, data, 0o600)
}

// writeTestPack writes a test pack and fails the test when it cannot.
func writeTestPack(t *testing.T, path string, sections []testSection, opts packOpts) {
	t.Helper()
	if err := writePackFile(path, sections, opts); err != nil {
		t.Fatal(err)
	}
}

// The layout constants of a pack, as internal/models/basaltpack defines them.
const (
	headerSize       = 64
	sectionEntrySize = 128
	sectionNameSize  = 64
)
