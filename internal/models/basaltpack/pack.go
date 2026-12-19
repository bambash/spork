// Package basaltpack reads what a Basalt pack is without loading it: the
// header, the section table, the list of parts and the meta section of a
// .basalt file.
//
// The reader takes a bounded amount of the file: the header region of 64 KiB
// and the meta section. It never reads the weights and never hashes a section.
// Every count, offset and size from the file is checked before it is used, so
// a damaged or hostile file gives an error and not a large allocation.
package basaltpack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Errors of Read and Parse. A returned error wraps one of them, so errors.Is
// tells the kinds apart. An error of the file system and the error of a
// context that ended are returned without a kind.
var (
	// ErrNotPack means the input does not start with the pack magic.
	ErrNotPack = errors.New("basaltpack: not a Basalt pack")
	// ErrUnsupportedVersion means the pack has a format version that this
	// reader does not know.
	ErrUnsupportedVersion = errors.New("basaltpack: unsupported pack version")
	// ErrTruncated means the file ends inside the header or the tables, so
	// nothing is known about the pack. It also means an input that holds
	// fewer bytes than the size that was given for it. A file that ends
	// after the tables is not an error: Complete reports it.
	ErrTruncated = errors.New("basaltpack: pack is truncated")
	// ErrCorrupt means a field of the pack is impossible, or is above a limit
	// of this reader. The error text says which field.
	ErrCorrupt = errors.New("basaltpack: pack is corrupt")
	// ErrNotFirstPart means the file is a later part of a pack. The section
	// table and the sizes of the parts are in the first part only, so the
	// reader needs that file, as the engine does.
	ErrNotFirstPart = errors.New("basaltpack: not the first part of a pack")
)

// Origin says where a reported value came from.
type Origin string

// The origins of a value.
const (
	// OriginHeader marks a value read from the header or the section table.
	OriginHeader Origin = "header"
	// OriginMetadata marks a value read from the meta section.
	OriginMetadata Origin = "metadata"
	// OriginFileName marks a value derived from the name of the file.
	OriginFileName Origin = "file name"
	// OriginUnknown marks a value that no source gave.
	OriginUnknown Origin = "unknown"
)

// Drafter is a kind of drafter that a pack can carry.
type Drafter string

// The drafter kinds, named after the sections that hold them.
const (
	DrafterMTP     Drafter = "mtp"
	DrafterDFlash2 Drafter = "dflash2"
	DrafterDMTP    Drafter = "dmtp"
	DrafterDFly    Drafter = "dfly"
	DrafterDSpark  Drafter = "dspark"
)

// Info is what a pack says about itself.
type Info struct {
	// Version is the format version of the pack: 2 or 3.
	Version uint32
	// PackID identifies a pack that has more than one part. It is zero for a
	// one-file pack.
	PackID [32]byte
	// Sections is the section table, in the order of the file.
	Sections []Section
	// Parts lists the files of the pack, the first part first. A one-file
	// pack has one entry.
	Parts []Part
	// StatedBytes is the size of the whole pack: the sum of the sizes that
	// the first part states for the parts.
	StatedBytes int64
	// DiskBytes is the sum of the sizes of the parts that are present.
	DiskBytes int64

	// HasVision reports a vision projector: a section named vision/mmproj.
	HasVision bool
	// Drafters lists the kinds of drafter that the pack carries, from the
	// section names. It is empty when the pack has no drafter.
	Drafters []Drafter
	// HasChatTemplate reports a chat template: a section named
	// tokenizer/chat_template.jinja, or the key tokenizer.chat_template in
	// the meta section.
	HasChatTemplate bool
	// ChatTemplateOrigin says what settled HasChatTemplate: OriginHeader
	// when the section table did, and OriginMetadata when the meta section
	// did. It is OriginUnknown when the pack has a meta section that the
	// reader could not read. HasChatTemplate is then false, and the pack
	// can still have a template.
	ChatTemplateOrigin Origin

	// Quant is the quantisation, for example "NVFP4" or "UD-IQ1_M". A pack
	// has no field for it, so the value is derived from the end of the file
	// name. It is empty when the name does not say.
	Quant string
	// QuantOrigin is OriginFileName when Quant is set, and OriginUnknown
	// when it is not.
	QuantOrigin Origin

	// Meta holds the facts of the meta section. It is nil when the pack has
	// no meta section, when the section is in a part that the reader cannot
	// see, and when that part is cut before the end of the section.
	Meta *Meta
}

// Section is one entry of the section table.
type Section struct {
	// Name is the name of the section, for example "meta" or "vision/mmproj".
	Name string
	// Part is the index of the part that holds the section. The first part
	// is 0.
	Part int
	// Offset is where the section starts in its part.
	Offset int64
	// Bytes is the size of the section.
	Bytes int64
	// SHA256 is the hash that the pack states for the section. The reader
	// does not check it: a pack is too large to hash on a read.
	SHA256 [32]byte
}

// Part is one file of a pack.
type Part struct {
	// Index is the position of the part. The first part is 0. In a pack
	// with more than one part, the file name of part n ends in the number
	// n+1 with two digits.
	Index int
	// StatedBytes is the size that the pack states for the part.
	StatedBytes int64
	// PackID is the pack ID that the first part states for the part.
	PackID [32]byte
	// Path is where Read looked for the part. It is empty when the name of
	// the first part does not give the names of the others, and when the
	// input was not a file.
	Path string
	// Present reports that the part is on disk. For a later part that
	// means a file at Path whose header names this pack, this part and the
	// stated size, or a file that is too short to hold a header. Parse
	// sees only its input, so it reports the first part as present and the
	// others as not.
	Present bool
	// Mismatch says why the file at Path is not this part. Such a file is
	// not present. It is empty when there is no such file.
	Mismatch Mismatch
	// DiskBytes is the real size of the part when it is present.
	DiskBytes int64
}

// Mismatch says how the header of a file differs from the header of the
// part that the pack states. A file with the name of a part can belong to
// another pack.
type Mismatch string

// The ways in which a file is not the part.
const (
	// MismatchNone means no difference was found.
	MismatchNone Mismatch = ""
	// MismatchNotPack means the file does not start with the pack magic.
	MismatchNotPack Mismatch = "not a pack"
	// MismatchPackID means the file has another pack ID.
	MismatchPackID Mismatch = "pack ID"
	// MismatchPartNumber means the file states another part number.
	MismatchPartNumber Mismatch = "part number"
	// MismatchSize means the file states another size for itself.
	MismatchSize Mismatch = "stated size"
)

// Meta holds the facts of the meta section.
type Meta struct {
	// Name is the name of the pack.
	Name string
	// Architecture is general.architecture of the source model.
	Architecture string
	// SourceName is general.name of the source model.
	SourceName string
	// ContextLength is the context length of the model in tokens. It is 0
	// when the meta section does not say.
	ContextLength int64
	// Sampling holds the sampling defaults of the source model.
	Sampling Sampling
	// License is the licence that the pack carries.
	License License
	// Sources lists the files that the pack was made from. The reader
	// looks at the first 1024 entries of the list and leaves out an entry
	// of more than 4 KiB.
	Sources []Source
	// KV holds the small scalar values of the GGUF keys of the source
	// model, within the limits of Values. A caller finds facts there that
	// this reader has no field for, such as the number of layers.
	KV Values
	// KVCut is the number of strings, numbers and bools among the GGUF keys
	// that KV does not hold because of a limit of Values: a value that
	// found no room in KV, and a value that Values leaves out, such as a
	// string of more than 256 bytes. When it is not 0, KV is cut: a key
	// that KV does not hold can be in the pack all the same, and a caller
	// must not read it as absent. Architecture, SourceName, ContextLength
	// and Sampling come from KV, so they can be missing for the same
	// reason.
	//
	// Two kinds of value do not count: a value under a key of more than 256
	// bytes, and the chat template, which Info.HasChatTemplate reports.
	// KVCut counts a value each time the reader passes it, so a value that
	// a later member of the same key replaces can count too.
	KVCut int
	// Raw is the whole meta section as the pack holds it. It also holds
	// the keys that this reader does not know. It can hold up to 64 MiB,
	// because a pack lists its tensors there. A caller that keeps an Info
	// for long should set it to nil.
	Raw json.RawMessage
}

// Sampling holds the sampling defaults of a model. A nil field is not set.
type Sampling struct {
	Temperature *float64
	TopP        *float64
	TopK        *int64
	MinP        *float64
}

// License is the licence of a model as a pack records it. A name or a text
// of more than 1 MiB is left out.
type License struct {
	// Name is the name of the licence, for example "Apache License 2.0".
	Name string
	// Text is the full text of the licence.
	Text string
}

// Source is one file that a pack was made from.
type Source struct {
	// Path is the name of the file.
	Path string
	// Bytes is the size of the file.
	Bytes int64
	// SHA256 is the SHA-256 of the whole file in hex, or empty.
	SHA256 string
	// Fingerprint is the fast fingerprint of the file in hex, or empty. The
	// converter writes it for a large file in place of a full hash: the
	// SHA-256 of the first 64 MiB, the last 64 MiB and the size.
	Fingerprint string
}

// Complete reports whether every part of the pack is present and has
// exactly the size that the pack states for it. A later part is present
// only when its header names this pack, this part and the stated size.
//
// Complete does not hash a section, so it does not find damage inside a
// part.
func (i *Info) Complete() bool {
	for _, p := range i.Parts {
		if !p.Present || p.DiskBytes != p.StatedBytes {
			return false
		}
	}
	return len(i.Parts) > 0
}

// Section returns the first section with the given name.
func (i *Info) Section(name string) (Section, bool) {
	for _, s := range i.Sections {
		if s.Name == name {
			return s, true
		}
	}
	return Section{}, false
}

// Read reads the pack whose first part is the file at path. It then looks
// beside that file for the other parts, reads the header of each, and
// reports which of them are present. The engine is given the same file.
//
// A part that is missing, cut short or from another pack is not an error,
// as long as the header and the tables of the first part are whole: Complete
// then reports false.
//
// Read stops with the error of ctx when ctx ends.
func Read(ctx context.Context, path string) (*Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read pack: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open pack: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat pack: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrNotPack, filepath.Base(path))
	}
	info, err := parseTables(f, st.Size(), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	if err := locateParts(ctx, info, path); err != nil {
		return nil, err
	}
	meta, ok := info.Section(metaSection)
	if !ok {
		return info, nil
	}
	if meta.Part == 0 {
		err = info.readMeta(ctx, f, st.Size(), meta)
	} else if p := info.Parts[meta.Part]; p.Present {
		err = info.readMetaFile(ctx, p.Path, meta)
	}
	if err != nil {
		return nil, err
	}
	return info, nil
}

// Parse reads a pack from r, which holds size bytes: the first part of the
// pack. It does not touch the file system. name is the name of the file and
// is used only for the facts that the name holds; it can be empty.
//
// Parse cannot see the other parts of a pack. It reports them as not present,
// and it leaves Meta nil when the meta section is in one of them.
//
// An input that is cut after the tables is not an error: the Info states the
// size that the pack should have, and Complete reports false.
//
// Parse stops with the error of ctx when ctx ends.
func Parse(ctx context.Context, r io.ReaderAt, size int64, name string) (*Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read pack: %w", err)
	}
	info, err := parseTables(r, size, name)
	if err != nil {
		return nil, err
	}
	if meta, ok := info.Section(metaSection); ok && meta.Part == 0 {
		if err := info.readMeta(ctx, r, size, meta); err != nil {
			return nil, err
		}
	}
	return info, nil
}

// locateParts fills in where the parts of a pack are and which are on disk.
// The engine finds part n by the number at the end of the name of part 1, so
// a first part with another name leaves the other parts without a path.
func locateParts(ctx context.Context, info *Info, path string) error {
	info.Parts[0].Path = path
	if len(info.Parts) == 1 {
		return nil
	}
	dir, base := filepath.Split(path)
	prefix, ext, ok := splitFirstPartName(base)
	if !ok {
		return nil
	}
	for n := 1; n < len(info.Parts); n++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("look for the parts of the pack: %w", err)
		}
		p := &info.Parts[n]
		p.Path = filepath.Join(dir, partName(prefix, n, ext))
		if err := checkPart(p); err != nil {
			return fmt.Errorf("part %d of the pack: %w", n+1, err)
		}
		info.DiskBytes += p.DiskBytes
	}
	return nil
}

// checkPart looks at the file at the path of a later part and reads its
// header. A file with the name of a part can be a part of another pack, so
// the name alone does not make the part present.
func checkPart(p *Part) error {
	st, err := os.Stat(p.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(p.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil {
		return err
	}
	size := st.Size()
	if size < headerSize {
		// A file without a whole header, such as a download that has just
		// begun. Nothing says that it is another file. Its size shows that
		// the part is not complete.
		p.Present, p.DiskBytes = true, size
		return nil
	}
	buf := make([]byte, headerSize)
	if err := readAt(f, buf, 0); err != nil {
		return fmt.Errorf("read the header: %w", err)
	}
	head := decodeHeader(buf)
	switch {
	case string(buf[:len(magic)]) != magic:
		p.Mismatch = MismatchNotPack
	case head.packID != p.PackID:
		p.Mismatch = MismatchPackID
	case head.part != p.Index:
		p.Mismatch = MismatchPartNumber
	case head.fileBytes != uint64(p.StatedBytes):
		p.Mismatch = MismatchSize
	default:
		p.Present, p.DiskBytes = true, size
	}
	return nil
}

// readMetaFile reads the meta section from a later part of the pack.
func (i *Info) readMetaFile(ctx context.Context, path string, meta Section) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open part %d of the pack: %w", meta.Part+1, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat part %d of the pack: %w", meta.Part+1, err)
	}
	return i.readMeta(ctx, f, st.Size(), meta)
}

// metaChunk is how much of the meta section the reader takes in one read.
// It checks the context between the reads.
const metaChunk = 1 << 20

// readMeta reads and decodes the meta section from the part that holds it.
// size is the real size of that part.
func (i *Info) readMeta(ctx context.Context, r io.ReaderAt, size int64, meta Section) error {
	if meta.Bytes > maxMetaBytes {
		return fmt.Errorf("%w: the meta section is %d bytes, the limit is %d", ErrCorrupt, meta.Bytes, maxMetaBytes)
	}
	if meta.Offset > size || meta.Bytes > size-meta.Offset {
		// The section is inside the size that the pack states for the part,
		// so the part is cut short: a download or a copy that did not
		// finish. The sizes of the parts report that. The facts of the
		// section are not known.
		return nil
	}
	raw := make([]byte, meta.Bytes)
	for done := int64(0); ; {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("read the meta section: %w", err)
		}
		if done == meta.Bytes {
			break
		}
		n := min(meta.Bytes-done, metaChunk)
		if err := readAt(r, raw[done:done+n], meta.Offset+done); err != nil {
			return fmt.Errorf("read the meta section: %w", err)
		}
		done += n
	}
	m, hasTemplate, err := parseMeta(raw)
	if err != nil {
		return err
	}
	i.Meta = m
	// The section table comes first: a template section settles the
	// question without the meta section.
	if i.ChatTemplateOrigin == OriginUnknown {
		i.HasChatTemplate, i.ChatTemplateOrigin = hasTemplate, OriginMetadata
	}
	return nil
}

// readAt fills p from r at off. A short read means the input is shorter than
// the caller was told, which is a truncated pack.
func readAt(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: wanted %d bytes at offset %d, got %d", ErrTruncated, len(p), off, n)
	}
	return err
}
