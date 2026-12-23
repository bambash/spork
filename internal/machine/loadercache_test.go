package machine

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The fixtures of this file build the glibc loader cache with the literal
// numbers of the format: a 20-byte magic, the entry count at byte 20, the
// byte order at byte 28, a 48-byte header and 24-byte entries. The flags are
// FLAG_ELF_LIBC6 with FLAG_X8664_LIB64 (0x0303) or FLAG_AARCH64_LIB64 (0x0a03),
// and FLAG_ELF_LIBC6 alone (0x0003) for i386. Names and paths are invented.

// cacheEntry is one entry of a test cache.
type cacheEntry struct {
	flags      uint32
	key, value string
}

// buildCache builds a cache of the new format with the entries in the order given.
func buildCache(entries ...cacheEntry) []byte {
	tableLen := 48 + len(entries)*24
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
	buf = append(buf, "glibc-ld.so.cache1.1"...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(entries)))
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(strs)))
	buf = append(buf, 2, 0, 0, 0)
	buf = binary.LittleEndian.AppendUint32(buf, 0)
	buf = append(buf, make([]byte, 12)...)
	buf = append(buf, table...)
	buf = append(buf, strs...)
	return buf
}

// exampleEntries are the entries of the fixture. The i386 entry and the arm64
// entry have the name of the x86-64 library, libexample.so.1, with their own
// paths. Only the flags decide which path counts for a processor.
var exampleEntries = []cacheEntry{
	{0x0303, "libexample.so.1", "/example/lib/libexample.so.1"},
	{0x0003, "libexample.so.1", "/example/lib32/libexample-i386.so.1"},
	{0x0303, "libexample.so.1", "/example/usr/lib/libexample.so.1"},
	{0x0a03, "libexample.so.1", "/example/arm/libexample-arm.so.1"},
}

func TestLoaderLibraries(t *testing.T) {
	oldTable := append([]byte("ld.so-1.7.0 an older table\x00"), buildCache(exampleEntries...)...)
	tests := []struct {
		name   string
		cache  []byte
		goarch string
		want   map[string][]string
	}{
		{"new format, x86-64", buildCache(exampleEntries...), "amd64", map[string][]string{
			"libexample.so.1": {"/example/lib/libexample.so.1", "/example/usr/lib/libexample.so.1"},
		}},
		{"new format, arm64 only the arm64 library", buildCache(exampleEntries...), "arm64", map[string][]string{
			"libexample.so.1": {"/example/arm/libexample-arm.so.1"},
		}},
		{"an older table before the new one", oldTable, "amd64", map[string][]string{
			"libexample.so.1": {"/example/lib/libexample.so.1", "/example/usr/lib/libexample.so.1"},
		}},
		{"an i386 library is left out", buildCache(exampleEntries[1]), "amd64", map[string][]string{}},
		{"an arm64 library is left out on x86-64", buildCache(exampleEntries[3]), "amd64", map[string][]string{}},
		{"an x86-64 library is left out on arm64", buildCache(exampleEntries[0]), "arm64", map[string][]string{}},
		{"no entries", buildCache(), "amd64", map[string][]string{}},
		{"a header only, with a zero count", buildCache()[:48], "amd64", map[string][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoaderLibraries(tt.cache, tt.goarch)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("libraries = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoaderLibrariesRefusesAnotherProcessor(t *testing.T) {
	for _, goarch := range []string{"386", "riscv64", ""} {
		if _, err := LoaderLibraries(buildCache(exampleEntries...), goarch); err == nil {
			t.Errorf("processor %q was accepted", goarch)
		}
	}
}

func TestLoaderLibrariesRefusesDamage(t *testing.T) {
	full := buildCache(exampleEntries...)
	modify := func(change func(b []byte) []byte) []byte {
		return change(append([]byte(nil), full...))
	}
	// The first entry of the table starts at byte 48 of the cache.
	const firstKeyAt = 48 + 4
	// The last text of this cache is the path of an x86-64 library.
	noEnd := buildCache(exampleEntries[0])
	noEnd = noEnd[:len(noEnd)-1]
	long := buildCache(cacheEntry{0x0303, "libexample.so.1", strings.Repeat("p", ldCacheTextMax+1)})
	tests := []struct {
		name  string
		cache []byte
	}{
		{"empty", nil},
		{"no magic", []byte("this is text, not a loader cache")},
		{"a header only, cut short", full[:30]},
		{"big endian", modify(func(b []byte) []byte { b[28] = 3; return b })},
		{"a count that is larger than the file", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[20:24], 1000)
			return b
		})},
		{"a count above the entry cap", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[20:24], ldCacheEntriesMax+1)
			return b
		})},
		{"an offset past the end", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[firstKeyAt:firstKeyAt+4], 0xFFFFF)
			return b
		})},
		{"an offset at the max uint32", modify(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[firstKeyAt:firstKeyAt+4], 0xFFFFFFFF)
			return b
		})},
		{"a string with no terminator", noEnd},
		{"a text of 4097 bytes", long},
		{"a name of 4097 bytes", buildCache(cacheEntry{0x0303, strings.Repeat("n", ldCacheTextMax+1), "/example/lib/x"})},
		{"more than 4 MiB of names and paths", bigTotal(1100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("the parser panicked on %q: %v", tt.name, r)
				}
			}()
			if _, err := LoaderLibraries(tt.cache, "amd64"); err == nil {
				t.Errorf("the damage %q was accepted", tt.name)
			}
		})
	}
}

// bigTotal returns a cache of n x86-64 entries that share one name and one
// path of the limit length. Each entry copies the name and the path, so the
// total is n times their length, and the file itself is about the same size.
func bigTotal(n int) []byte {
	path := strings.Repeat("p", ldCacheTextMax)
	entries := make([]cacheEntry, n)
	for i := range entries {
		entries[i] = cacheEntry{0x0303, "libexample.so.1", path}
	}
	return buildCache(entries...)
}

// TestLoaderLibrariesLimitsTheTotalText checks both sides of the total limit:
// 1000 entries of the shared path copy 4,111,000 bytes and pass, and 1100
// entries copy more than 4 MiB and are refused.
func TestLoaderLibrariesLimitsTheTotalText(t *testing.T) {
	got, err := LoaderLibraries(bigTotal(1000), "amd64")
	if err != nil {
		t.Fatalf("1000 entries under the total limit were refused: %v", err)
	}
	if n := len(got["libexample.so.1"]); n != 1000 {
		t.Errorf("1000 entries kept %d paths", n)
	}
	if _, err := LoaderLibraries(bigTotal(1100), "amd64"); err == nil {
		t.Errorf("1100 entries copying more than 4 MiB were accepted")
	}
}

// TestLoaderLibrariesAcceptsTextAtTheLimit checks that a text of exactly the
// limit parses, and that its value is kept whole.
func TestLoaderLibrariesAcceptsTextAtTheLimit(t *testing.T) {
	long := strings.Repeat("p", ldCacheTextMax)
	got, err := LoaderLibraries(buildCache(cacheEntry{0x0303, "libexample.so.1", long}), "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string][]string{"libexample.so.1": {long}}) {
		t.Errorf("the text at the limit was not kept whole")
	}
}

// TestLoaderLibrariesNeverPanics runs the parser on cut files, on random
// bytes and on the fixture with each byte changed. Each call runs under a
// recover, so a panic fails only its own row and the other rows still run.
func TestLoaderLibrariesNeverPanics(t *testing.T) {
	full := buildCache(exampleEntries...)
	check := func(name string, b []byte) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: the parser panicked: %v", name, r)
			}
		}()
		_, _ = LoaderLibraries(b, "amd64")
		_, _ = LoaderLibraries(b, "arm64")
	}
	for n := range len(full) + 1 {
		check(fmt.Sprintf("prefix of %d bytes", n), full[:n])
	}
	for i := range full {
		for _, v := range []byte{0x00, 0x03, 0xFF} {
			b := append([]byte(nil), full...)
			b[i] = v
			check(fmt.Sprintf("byte %d set to %#x", i, v), b)
		}
	}
	seed := uint32(1)
	for range 200 {
		b := make([]byte, 0, 512)
		for range 512 {
			seed = seed*1664525 + 1013904223
			b = append(b, byte(seed>>24))
		}
		check("random bytes", b)
		check("random bytes after the magic", append([]byte("glibc-ld.so.cache1.1"), b...))
	}
}
