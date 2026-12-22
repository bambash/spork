package doctor

import (
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

// loaderEntry is one entry of a loader cache that a test builds.
type loaderEntry struct {
	flags uint32
	key   string
	value string
}

// loaderCache builds a loader cache of the new format, with the entries in the
// order given. The names and the paths are invented. The last text of the
// table is the value of the last entry.
func loaderCache(entries ...loaderEntry) []byte {
	headerLen := ldCacheHeaderLen + len(entries)*ldCacheEntryLen
	var table, strs []byte
	text := func(s string) uint32 {
		off := uint32(headerLen + len(strs))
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
	buf = append(buf, ldCacheMagic...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(entries)))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(strs)))
	buf = append(buf, 2, 0, 0, 0) // flags: little endian, then padding
	buf = binary.LittleEndian.AppendUint32(buf, 0)
	buf = append(buf, make([]byte, 12)...)
	buf = append(buf, table...)
	buf = append(buf, strs...)
	return buf
}

// exampleEntries are the entries of the fixture: two paths of one x86-64
// library, and one i386 library that is left out.
var exampleEntries = []loaderEntry{
	{0x0303, "libexample.so.1", "/example/lib/libexample.so.1"},
	{0x0003, "libexample-i386.so.1", "/example/lib32/libexample-i386.so.1"},
	{0x0303, "libexample.so.1", "/example/usr/lib/libexample.so.1"},
}

func TestLoaderLibraries(t *testing.T) {
	oldTable := append([]byte("ld.so-1.7.0 an older table\x00"), loaderCache(exampleEntries...)...)
	tests := []struct {
		name  string
		cache []byte
		want  map[string][]string
	}{
		{"new format", loaderCache(exampleEntries...), map[string][]string{
			"libexample.so.1": {"/example/lib/libexample.so.1", "/example/usr/lib/libexample.so.1"},
		}},
		{"an older table before the new one", oldTable, map[string][]string{
			"libexample.so.1": {"/example/lib/libexample.so.1", "/example/usr/lib/libexample.so.1"},
		}},
		{"an i386 library is left out", loaderCache(exampleEntries[1]), map[string][]string{}},
		{"no entries", loaderCache(), map[string][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loaderLibraries(tt.cache)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("libraries = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoaderLibrariesRefusesDamage(t *testing.T) {
	// modify returns a copy of the fixture with one change.
	modify := func(change func(b []byte) []byte) []byte {
		return change(append([]byte(nil), loaderCache(exampleEntries...)...))
	}
	// The first entry of the table starts at byte 48 of the cache.
	const firstKeyAt = ldCacheHeaderLen + 4
	tests := []struct {
		name  string
		cache []byte
	}{
		{"empty", nil},
		{"no magic", []byte("this is text, not a loader cache")},
		{"a header cut short", loaderCache(exampleEntries...)[:30]},
		{"big endian", modify(func(b []byte) []byte { b[ldCacheFlagsAt] = 3; return b })},
		{"a count that is too large", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[20:24], 1000)
			return b
		})},
		{"an offset outside the table", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[firstKeyAt:firstKeyAt+4], 0xFFFFF)
			return b
		})},
		{"a text without an end", loaderCache(exampleEntries...)[:len(loaderCache(exampleEntries...))-1]},
		{"a text of 4097 bytes", loaderCache(loaderEntry{0x0303, "libexample.so.1", strings.Repeat("p", ldCacheTextMax+1)})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loaderLibraries(tt.cache); err == nil {
				t.Errorf("loaderLibraries accepted the damage %q", tt.name)
			}
		})
	}
}

// TestLoaderLibrariesAcceptsTextAtTheLimit checks that a text of exactly the
// limit parses, and that its value is kept whole.
func TestLoaderLibrariesAcceptsTextAtTheLimit(t *testing.T) {
	long := strings.Repeat("p", ldCacheTextMax)
	got, err := loaderLibraries(loaderCache(loaderEntry{0x0303, "libexample.so.1", long}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string][]string{"libexample.so.1": {long}}) {
		t.Errorf("the text at the limit was not kept whole")
	}
}

// TestLoaderLibrariesSurvivesDamagedBytes reads every prefix of the fixture,
// and the fixture with each byte changed. A reader that reads out of range
// panics, and the test fails with the panic.
func TestLoaderLibrariesSurvivesDamagedBytes(t *testing.T) {
	full := loaderCache(exampleEntries...)
	for n := range len(full) + 1 {
		_, _ = loaderLibraries(full[:n])
	}
	for i := range full {
		for _, v := range []byte{0x00, 0xFF} {
			b := append([]byte(nil), full...)
			b[i] = v
			_, _ = loaderLibraries(b)
		}
	}
}
