package basaltpack

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
)

// The layout of a pack. All numbers are little-endian.
//
//	offset 0   file header, 64 bytes:
//	           magic[8] version:u32 sections:u32 file_bytes:u64
//	           part:u8 extra_parts:u8 reserved[6] pack_id[32]
//	offset 64  section entries, 128 bytes each:
//	           name[64] offset:u64 bytes:u64 sha256[32] part:u8 reserved[15]
//	then       part entries, 40 bytes each, in the first part only:
//	           bytes:u64 pack_id[32]
const (
	magic            = "BASALTMF"
	headerSize       = 64
	sectionEntrySize = 128
	sectionNameSize  = 64
	partEntrySize    = 40

	// headerRegion is the start of the first part that holds the header and
	// both tables. The first section starts after it.
	headerRegion = 64 << 10

	// MaxSections is the largest section table that fits in the header region.
	MaxSections = (headerRegion - headerSize) / sectionEntrySize
	// MaxParts is the largest number of files in one pack. The part number
	// in a file name has two digits.
	MaxParts = 99

	// maxMetaBytes limits the meta section. The section lists every tensor
	// of the pack, so it can be megabytes; it is far below this limit.
	maxMetaBytes = 64 << 20

	metaSection = "meta"
)

// parseTables reads the header region of the first part: the header, the
// section table and the part table. It fills in everything that those and
// the file name give.
func parseTables(r io.ReaderAt, size int64, name string) (*Info, error) {
	buf := make([]byte, max(0, min(size, headerRegion)))
	if err := readAt(r, buf, 0); err != nil {
		return nil, fmt.Errorf("read the pack header: %w", err)
	}
	if len(buf) < len(magic) {
		// A file that stops inside the magic is cut short. Any other short
		// file is something else.
		if strings.HasPrefix(magic, string(buf)) {
			return nil, fmt.Errorf("%w: the file has %d bytes, the header needs %d", ErrTruncated, len(buf), headerSize)
		}
		return nil, ErrNotPack
	}
	if string(buf[:len(magic)]) != magic {
		return nil, ErrNotPack
	}
	if len(buf) < headerSize {
		return nil, fmt.Errorf("%w: the file has %d bytes, the header needs %d", ErrTruncated, len(buf), headerSize)
	}

	le := binary.LittleEndian
	head := decodeHeader(buf)
	version, sections, fileBytes := head.version, head.sections, head.fileBytes
	if version != 2 && version != 3 {
		return nil, fmt.Errorf("%w: version %d", ErrUnsupportedVersion, version)
	}
	part, extra := head.part, head.extraParts

	info := &Info{Version: version, QuantOrigin: OriginUnknown, DiskBytes: max(0, size)}
	if version == 2 {
		// A version 2 pack is always one file. Its header keeps the bytes
		// of the part fields and of the pack ID in reserve.
		part, extra = 0, 0
	} else {
		info.PackID = head.packID
	}

	if sections > MaxSections {
		return nil, fmt.Errorf("%w: %d sections, the limit is %d", ErrCorrupt, sections, MaxSections)
	}
	if extra > MaxParts-1 {
		return nil, fmt.Errorf("%w: %d parts, the limit is %d", ErrCorrupt, extra+1, MaxParts)
	}
	if part > extra {
		return nil, fmt.Errorf("%w: the file says it is part %d of %d", ErrCorrupt, part+1, extra+1)
	}
	if part != 0 {
		return nil, fmt.Errorf("%w: the file is part %d of %d", ErrNotFirstPart, part+1, extra+1)
	}

	partTable := headerSize + int(sections)*sectionEntrySize
	tableEnd := int64(partTable + extra*partEntrySize)
	if tableEnd > headerRegion {
		return nil, fmt.Errorf("%w: the tables need %d bytes, the header region has %d", ErrCorrupt, tableEnd, headerRegion)
	}
	if tableEnd > int64(len(buf)) {
		return nil, fmt.Errorf("%w: the tables need %d bytes, the file has %d", ErrTruncated, tableEnd, len(buf))
	}
	if fileBytes > math.MaxInt64 || int64(fileBytes) < tableEnd {
		return nil, fmt.Errorf("%w: the header states a file size of %d bytes", ErrCorrupt, fileBytes)
	}

	info.Parts = make([]Part, extra+1)
	info.Parts[0] = Part{StatedBytes: int64(fileBytes), PackID: info.PackID, Present: true, DiskBytes: info.DiskBytes}
	info.StatedBytes = int64(fileBytes)
	for n := 1; n <= extra; n++ {
		entry := buf[partTable+(n-1)*partEntrySize:][:partEntrySize]
		b := le.Uint64(entry)
		if b > math.MaxInt64 || int64(b) > math.MaxInt64-info.StatedBytes {
			return nil, fmt.Errorf("%w: part %d has a size of %d bytes", ErrCorrupt, n+1, b)
		}
		p := Part{Index: n, StatedBytes: int64(b)}
		copy(p.PackID[:], entry[8:])
		info.Parts[n] = p
		info.StatedBytes += int64(b)
	}

	info.Sections = make([]Section, sections)
	for n := range info.Sections {
		entry := buf[headerSize+n*sectionEntrySize:][:sectionEntrySize]
		s, err := parseSection(entry, info, tableEnd)
		if err != nil {
			return nil, fmt.Errorf("section %d (%q): %w", n, s.Name, err)
		}
		info.Sections[n] = s
	}

	info.deriveFromSections()
	if q := quantFromName(name, len(info.Parts)); q != "" {
		info.Quant, info.QuantOrigin = q, OriginFileName
	}
	return info, nil
}

// parseSection decodes one section entry and checks it against the size of
// the part that holds it. tableEnd is the first byte after the tables of the
// first part. On an error it still returns the name of the section.
func parseSection(entry []byte, info *Info, tableEnd int64) (Section, error) {
	le := binary.LittleEndian
	rawName := entry[:sectionNameSize]
	if n := bytes.IndexByte(rawName, 0); n >= 0 {
		rawName = rawName[:n]
	}
	s := Section{Name: string(rawName)}
	offset := le.Uint64(entry[64:])
	size := le.Uint64(entry[72:])
	copy(s.SHA256[:], entry[80:112])
	if info.Version > 2 {
		s.Part = int(entry[112])
	}
	if s.Part >= len(info.Parts) {
		return s, fmt.Errorf("%w: it is in part %d, the pack has %d", ErrCorrupt, s.Part+1, len(info.Parts))
	}
	partBytes := uint64(info.Parts[s.Part].StatedBytes)
	if offset > partBytes || size > partBytes-offset {
		return s, fmt.Errorf("%w: offset %d and size %d are outside the part, which has %d bytes", ErrCorrupt, offset, size, partBytes)
	}
	s.Offset, s.Bytes = int64(offset), int64(size)
	if s.Part == 0 && s.Bytes > 0 && s.Offset < tableEnd {
		return s, fmt.Errorf("%w: offset %d is inside the header and its tables", ErrCorrupt, offset)
	}
	return s, nil
}

// fileHeader is the fixed header at the start of each file of a pack.
type fileHeader struct {
	version    uint32
	sections   uint32
	fileBytes  uint64
	part       int
	extraParts int
	packID     [32]byte
}

// decodeHeader decodes the header in the first headerSize bytes of buf. The
// caller checks the magic.
func decodeHeader(buf []byte) fileHeader {
	le := binary.LittleEndian
	h := fileHeader{
		version:    le.Uint32(buf[8:]),
		sections:   le.Uint32(buf[12:]),
		fileBytes:  le.Uint64(buf[16:]),
		part:       int(buf[24]),
		extraParts: int(buf[25]),
	}
	copy(h.packID[:], buf[32:headerSize])
	return h
}

// deriveFromSections sets the facts that the section names tell.
func (i *Info) deriveFromSections() {
	found := map[Drafter]bool{}
	// The section table settles the question of the chat template, unless
	// the pack has a meta section: that can hold a template too.
	i.ChatTemplateOrigin = OriginHeader
	for _, s := range i.Sections {
		if s.Name == metaSection && !i.HasChatTemplate {
			i.ChatTemplateOrigin = OriginUnknown
		}
		switch {
		case s.Name == "vision/mmproj":
			i.HasVision = true
		case s.Name == "tokenizer/chat_template.jinja":
			i.HasChatTemplate, i.ChatTemplateOrigin = true, OriginHeader
		case strings.HasPrefix(s.Name, "mtp/"):
			found[DrafterMTP] = true
		case s.Name == "dflash2":
			found[DrafterDFlash2] = true
		case s.Name == "dmtp":
			found[DrafterDMTP] = true
		case s.Name == "dfly":
			found[DrafterDFly] = true
		case s.Name == "dspark/gguf":
			found[DrafterDSpark] = true
		}
	}
	for _, d := range []Drafter{DrafterMTP, DrafterDFlash2, DrafterDMTP, DrafterDFly, DrafterDSpark} {
		if found[d] {
			i.Drafters = append(i.Drafters, d)
		}
	}
}
