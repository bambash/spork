package machine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// The layout of the glibc loader cache (sysdeps/generic/dl-cache.h, glibc
// 2.39). The table of this format starts at its magic. Its header has 48
// bytes, and each entry 24. Every offset in the table counts from the magic.
const (
	ldCacheMagic     = "glibc-ld.so.cache1.1"
	ldCacheHeaderLen = 48
	ldCacheEntryLen  = 24
	// ldCacheCountAt is the byte of the header with the entry count.
	ldCacheCountAt = 20
	// ldCacheFlagsAt is the byte of the header with the byte order.
	ldCacheFlagsAt = 28
	// ldCacheTextMax is the longest library name or path that Spork reads,
	// without its zero byte. It is the longest path that Linux takes.
	ldCacheTextMax = 4096
	// ldCacheTextTotalMax is the most bytes of names and paths that one parse
	// copies. Each matching entry copies its text, so the total bounds the
	// memory of a damaged cache whose entries share one long text. A real
	// cache holds a few hundred kilobytes of text.
	ldCacheTextTotalMax = 4 << 20
	// ldCacheEntriesMax is the largest entry count that Spork reads. A real
	// cache holds a few thousand entries. Above the cap the reader refuses the
	// whole cache, and the caller reports that it could not read it.
	ldCacheEntriesMax = 1 << 18
)

// loaderFlags returns the flags of an entry for the glibc loader of a
// processor. The values are FLAG_ELF_LIBC6 (0x0003) with FLAG_X8664_LIB64
// (0x0300) or FLAG_AARCH64_LIB64 (0x0a00), from sysdeps/generic/ldconfig.h of
// glibc. The flags name the architecture, so a library of another processor
// has other flags.
func loaderFlags(goarch string) (uint32, error) {
	switch goarch {
	case "amd64":
		return 0x0303, nil
	case "arm64":
		return 0x0a03, nil
	}
	return 0, fmt.Errorf("the loader cache has no flags for the processor %q", goarch)
}

// LoaderLibraries returns the paths of each library of a processor in a
// glibc loader cache, by library name, in the order of the cache. goarch is
// the Go name of the processor: "amd64" or "arm64". A library of another
// processor is left out.
//
// The function reads only the bytes that it is given and never panics on
// damaged bytes. Each one that it cannot read is an error. The limits are:
// at most ldCacheEntriesMax entries, at most ldCacheTextMax bytes in one
// name or path, and at most ldCacheTextTotalMax bytes of names and paths
// copied in one parse. The caller limits the size of the file.
func LoaderLibraries(cache []byte, goarch string) (map[string][]string, error) {
	want, err := loaderFlags(goarch)
	if err != nil {
		return nil, err
	}
	at := bytes.Index(cache, []byte(ldCacheMagic))
	if at < 0 {
		return nil, errors.New("the loader cache has no table of this format")
	}
	data := cache[at:]
	if len(data) < ldCacheHeaderLen {
		return nil, errors.New("the loader cache table is shorter than its header")
	}
	switch data[ldCacheFlagsAt] & 3 {
	case 0, 2:
	default:
		return nil, errors.New("the loader cache has another byte order")
	}
	count := uint64(binary.LittleEndian.Uint32(data[ldCacheCountAt : ldCacheCountAt+4]))
	if count > ldCacheEntriesMax {
		return nil, fmt.Errorf("the loader cache lists more than %d entries", ldCacheEntriesMax)
	}
	if uint64(len(data)) < ldCacheHeaderLen+count*ldCacheEntryLen {
		return nil, errors.New("the loader cache is shorter than its entry count")
	}
	libs := map[string][]string{}
	copied := 0
	for i := range count {
		e := data[ldCacheHeaderLen+i*ldCacheEntryLen:]
		if binary.LittleEndian.Uint32(e[0:4]) != want {
			continue
		}
		key, err := cacheText(data, binary.LittleEndian.Uint32(e[4:8]))
		if err != nil {
			return nil, fmt.Errorf("read a library name of the loader cache: %w", err)
		}
		value, err := cacheText(data, binary.LittleEndian.Uint32(e[8:12]))
		if err != nil {
			return nil, fmt.Errorf("read a library path of the loader cache: %w", err)
		}
		copied += len(key) + len(value)
		if copied > ldCacheTextTotalMax {
			return nil, fmt.Errorf("the names and paths of the loader cache for this processor are more than %d bytes", ldCacheTextTotalMax)
		}
		libs[key] = append(libs[key], value)
	}
	return libs, nil
}

// cacheText returns the zero-terminated text at an offset of the table. A
// text longer than ldCacheTextMax is an error. Each entry copies its text, so
// the bound keeps the memory of many entries that point at one long text small.
func cacheText(data []byte, off uint32) (string, error) {
	if uint64(off) >= uint64(len(data)) {
		return "", errors.New("the offset is outside the table")
	}
	rest := data[off:]
	look := min(len(rest), ldCacheTextMax+1)
	end := bytes.IndexByte(rest[:look], 0)
	if end < 0 {
		if len(rest) > ldCacheTextMax {
			return "", errors.New("the text is longer than the limit")
		}
		return "", errors.New("the text has no end")
	}
	return string(rest[:end]), nil
}
