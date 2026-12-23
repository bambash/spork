package winsys

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// GPUProcessMemory is the dedicated GPU memory that one process uses on one
// adapter.
type GPUProcessMemory struct {
	// PID is the process ID.
	PID uint32
	// Adapter tells two adapters apart. It means nothing after a restart of
	// Windows.
	Adapter string
	// DedicatedBytes counts memory that is reserved for the GPU. It counts no
	// normal RAM that the GPU can use. Memory that two processes share is in
	// the number of both.
	DedicatedBytes uint64
	// Unreadable says that Windows gave no valid value for this process on this
	// adapter. DedicatedBytes is then zero and is not a reading. A sum that
	// includes this entry would be too low, so a caller must not use it.
	Unreadable bool
}

// pdhStatusNewData is the status of a counter value that is valid and new.
// Status 0 is valid data too. Any higher status is not a reading.
const pdhStatusNewData uint32 = 1

// parseGPUInstance reads the instance name of a GPU process counter. The name
// has the form pid_<pid>_luid_<adapter>, for example
// pid_1234_luid_0x00000000_0x0000ABCD_phys_0. It returns the process ID and
// the adapter, which is everything from luid_ on, in lower case. ok is false
// for any other name.
func parseGPUInstance(name string) (pid uint32, adapter string, ok bool) {
	rest, found := strings.CutPrefix(name, "pid_")
	if !found {
		return 0, "", false
	}
	digits, rest, found := strings.Cut(rest, "_")
	if !found || digits == "" {
		return 0, "", false
	}
	id, err := strconv.ParseUint(digits, 10, 32)
	if err != nil {
		return 0, "", false
	}
	tail, found := strings.CutPrefix(rest, "luid_")
	if !found || tail == "" {
		return 0, "", false
	}
	return uint32(id), "luid_" + strings.ToLower(tail), true
}

// counterItemSize is the size of one PDH_FMT_COUNTERVALUE_ITEM_W on a 64-bit
// system: the name pointer, the status with 4 unused bytes, and the 64-bit
// value.
const counterItemSize = 24

// counterItem is one item of a formatted counter array.
type counterItem struct {
	name   string
	status uint32
	value  int64
}

// decodeCounterItems reads count items of a formatted counter array from buf.
// buf starts at the address base. Windows writes the names into the same
// buffer, after the items, and each name pointer is an address in it. So the
// offset of a name is its pointer minus base. An item whose name lies outside
// buf is an error, and so is a count that does not fit in buf.
func decodeCounterItems(buf []byte, base uintptr, count int) ([]counterItem, error) {
	if count < 0 || count > len(buf)/counterItemSize {
		return nil, fmt.Errorf("decode %d counter items from %d bytes: the items do not fit", count, len(buf))
	}
	items := make([]counterItem, 0, count)
	for i := range count {
		raw := buf[i*counterItemSize : (i+1)*counterItemSize]
		pointer := uintptr(binary.LittleEndian.Uint64(raw[0:8]))
		name, err := utf16NameAt(buf, base, pointer)
		if err != nil {
			return nil, fmt.Errorf("decode counter item %d: %w", i, err)
		}
		items = append(items, counterItem{
			name:   name,
			status: binary.LittleEndian.Uint32(raw[8:12]),
			value:  int64(binary.LittleEndian.Uint64(raw[16:24])),
		})
	}
	return items, nil
}

// utf16NameAt reads the zero-terminated UTF-16 text at pointer, which lies in
// buf. A text without a zero ends at the end of buf.
func utf16NameAt(buf []byte, base, pointer uintptr) (string, error) {
	if pointer < base || pointer-base >= uintptr(len(buf)) {
		return "", fmt.Errorf("name at address %#x is outside the buffer", pointer)
	}
	var units []uint16
	for offset := int(pointer - base); offset+2 <= len(buf); offset += 2 {
		unit := binary.LittleEndian.Uint16(buf[offset : offset+2])
		if unit == 0 {
			break
		}
		units = append(units, unit)
	}
	return string(utf16.Decode(units)), nil
}

// gpuEntriesOf turns the items of a GPU process counter into entries. It
// leaves out a name that is not a GPU process instance. An item with a status
// above pdhStatusNewData or a negative value is kept as an unreadable entry:
// its process still counts, so a sum that leaves it out would be too low.
func gpuEntriesOf(items []counterItem) []GPUProcessMemory {
	var entries []GPUProcessMemory
	for _, item := range items {
		pid, adapter, ok := parseGPUInstance(item.name)
		if !ok {
			continue
		}
		entry := GPUProcessMemory{PID: pid, Adapter: adapter}
		if item.status > pdhStatusNewData || item.value < 0 {
			entry.Unreadable = true
		} else {
			entry.DedicatedBytes = uint64(item.value)
		}
		entries = append(entries, entry)
	}
	return entries
}
