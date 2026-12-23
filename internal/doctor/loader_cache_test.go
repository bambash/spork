package doctor

import (
	"encoding/binary"
)

// loaderEntry is one entry of a loader cache that a test builds.
type loaderEntry struct {
	flags uint32
	key   string
	value string
}

// loaderCache builds a loader cache of the new format, with the entries in the
// order given. The names and the paths are invented. The layout is the one of
// the glibc loader cache: a 48-byte header and 24-byte entries. The parser
// itself is tested in internal/machine.
func loaderCache(entries ...loaderEntry) []byte {
	const (
		magic     = "glibc-ld.so.cache1.1"
		headerLen = 48
	)
	tableLen := headerLen + len(entries)*24
	var table, strs []byte
	text := func(s string) uint32 {
		off := uint32(tableLen + len(strs))
		strs = append(append(strs, s...), 0)
		return off
	}
	for _, e := range entries {
		k := text(e.key)
		v := text(e.value)
		table = binary.LittleEndian.AppendUint32(table, e.flags)
		table = binary.LittleEndian.AppendUint32(table, k)
		table = binary.LittleEndian.AppendUint32(table, v)
		table = append(table, make([]byte, 12)...)
	}
	var buf []byte
	buf = append(buf, magic...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(entries)))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(strs)))
	buf = append(buf, 2, 0, 0, 0) // flags: little endian, then padding
	buf = binary.LittleEndian.AppendUint32(buf, 0)
	buf = append(buf, make([]byte, 12)...)
	buf = append(buf, table...)
	buf = append(buf, strs...)
	return buf
}
