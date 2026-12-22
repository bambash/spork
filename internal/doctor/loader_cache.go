package doctor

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
	// ldCacheFlagsAt is the byte of the header with the byte order.
	ldCacheFlagsAt = 28
	// ldCacheX8664Glibc is the flag of an entry for the glibc loader on
	// x86-64. An i386 library has 0x0003 and is left out.
	ldCacheX8664Glibc = 0x0303
	// ldCacheTextMax is the longest library name or path that Spork reads,
	// without its zero byte. A real name or path is far shorter.
	ldCacheTextMax = 4096
)

// loaderLibraries returns the paths of each x86-64 library in a loader cache,
// by library name, in the order of the cache. It reads only the bytes that it
// is given and never panics on damaged bytes: each one that it cannot read is
// an error.
func loaderLibraries(cache []byte) (map[string][]string, error) {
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
	count := uint64(binary.LittleEndian.Uint32(data[20:24]))
	if uint64(len(data)) < ldCacheHeaderLen+count*ldCacheEntryLen {
		return nil, errors.New("the loader cache is shorter than its entry count")
	}
	libs := map[string][]string{}
	for i := range count {
		e := data[ldCacheHeaderLen+i*ldCacheEntryLen:]
		if binary.LittleEndian.Uint32(e[0:4]) != ldCacheX8664Glibc {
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
