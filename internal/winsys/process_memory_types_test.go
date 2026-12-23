package winsys

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseGPUInstance(t *testing.T) {
	tests := []struct {
		name        string
		instance    string
		wantPID     uint32
		wantAdapter string
		wantOK      bool
	}{
		{
			name:        "a process on one adapter",
			instance:    "pid_1234_luid_0x00000000_0x0000ABCD_phys_0",
			wantPID:     1234,
			wantAdapter: "luid_0x00000000_0x0000abcd_phys_0",
			wantOK:      true,
		},
		{
			name:        "a second adapter of the same process",
			instance:    "pid_1234_luid_0x00000000_0x00001234_phys_0",
			wantPID:     1234,
			wantAdapter: "luid_0x00000000_0x00001234_phys_0",
			wantOK:      true,
		},
		{
			name:     "the total of the counter",
			instance: "_Total",
			wantOK:   false,
		},
		{
			name:     "no number",
			instance: "pid__luid_0x00000000_0x0000ABCD_phys_0",
			wantOK:   false,
		},
		{
			name:     "a number that is not a process ID",
			instance: "pid_12x_luid_0x00000000_0x0000ABCD_phys_0",
			wantOK:   false,
		},
		{
			name:     "a name too short for an adapter",
			instance: "pid_1234",
			wantOK:   false,
		},
		{
			name:     "no adapter after the number",
			instance: "pid_1234_luid_",
			wantOK:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pid, adapter, ok := parseGPUInstance(tt.instance)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if pid != tt.wantPID || adapter != tt.wantAdapter {
				t.Errorf("parseGPUInstance = (%d, %q), want (%d, %q)", pid, adapter, tt.wantPID, tt.wantAdapter)
			}
		})
	}
}

// fakeBase is the address of the fake buffer. Names point into the buffer at
// fakeBase plus their offset.
const fakeBase uintptr = 0x7000_0000

// encodeItems builds a formatted counter array in the layout of Windows: the
// items first, then the UTF-16 names with a zero after each one. The buffer
// starts at the address base. A name whose pointer is given in pointers
// overrides the address that the item gets.
func encodeItems(items []counterItem, base uintptr, pointers []uintptr) []byte {
	const itemSize = 24
	names := make([]byte, 0)
	offsets := make([]int, len(items))
	for i, item := range items {
		offsets[i] = len(items)*itemSize + len(names)
		for _, unit := range utf16.Encode([]rune(item.name)) {
			names = binary.LittleEndian.AppendUint16(names, unit)
		}
		names = binary.LittleEndian.AppendUint16(names, 0)
	}
	buf := make([]byte, len(items)*itemSize, len(items)*itemSize+len(names))
	for i, item := range items {
		raw := buf[i*itemSize : (i+1)*itemSize]
		pointer := base + uintptr(offsets[i])
		if pointers != nil {
			pointer = pointers[i]
		}
		binary.LittleEndian.PutUint64(raw[0:8], uint64(pointer))
		binary.LittleEndian.PutUint32(raw[8:12], item.status)
		binary.LittleEndian.PutUint64(raw[16:24], uint64(item.value))
	}
	return append(buf, names...)
}

func TestDecodeCounterItemsReadsTwoItems(t *testing.T) {
	// The values and the names are invented.
	want := []counterItem{
		{name: "pid_1111_luid_0x00000000_0x00000001_phys_0", status: 0, value: 3 << 30},
		{name: "pid_2222_luid_0x00000000_0x00000002_phys_0", status: 1, value: 0},
	}
	// The second address shows that the offsets are relative to the start of
	// the buffer, not to a fixed address.
	for _, base := range []uintptr{fakeBase, 0x0040_0000} {
		buf := encodeItems(want, base, nil)
		got, err := decodeCounterItems(buf, base, len(want))
		if err != nil {
			t.Fatalf("decodeCounterItems at %#x: %v", base, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("decodeCounterItems at %#x = %+v, want %+v", base, got, want)
		}
	}
}

func TestDecodeCounterItemsRejectsANameOutsideTheBuffer(t *testing.T) {
	items := []counterItem{{name: "pid_1111_luid_0x00000000_0x00000001_phys_0", value: 1}}
	// The pointer is far past the end of the buffer.
	buf := encodeItems(items, fakeBase, []uintptr{fakeBase + 1<<20})
	if _, err := decodeCounterItems(buf, fakeBase, 1); err == nil {
		t.Error("decodeCounterItems: no error for a name outside the buffer")
	}
	// The pointer is below the start of the buffer.
	buf = encodeItems(items, fakeBase, []uintptr{fakeBase - 8})
	if _, err := decodeCounterItems(buf, fakeBase, 1); err == nil {
		t.Error("decodeCounterItems: no error for a name below the buffer")
	}
}

func TestDecodeCounterItemsRejectsACountThatDoesNotFit(t *testing.T) {
	// The buffer holds one item and no name: two items do not fit in it. The
	// error must be the count error, not a name error, so the text is checked.
	buf := make([]byte, counterItemSize+4)
	_, err := decodeCounterItems(buf, fakeBase, 2)
	if err == nil || !strings.Contains(err.Error(), "do not fit") {
		t.Errorf("decodeCounterItems error = %v, want the count error", err)
	}
	if _, err := decodeCounterItems(buf, fakeBase, -1); err == nil {
		t.Error("decodeCounterItems: no error for a negative count")
	}
}

func TestGPUEntriesOfKeepsAnInvalidReadingAsUnreadable(t *testing.T) {
	// The names and values are invented. The total of the counter has no
	// process, so it is left out whatever its value.
	items := []counterItem{
		{name: "pid_1111_luid_0x00000000_0x00000001_phys_0", status: 0, value: 100},
		{name: "pid_1111_luid_0x00000000_0x00000002_phys_0", status: 2, value: 200},
		{name: "pid_1111_luid_0x00000000_0x00000003_phys_0", status: 0, value: -1},
		{name: "_Total", status: 0, value: 300},
	}
	want := []GPUProcessMemory{
		{PID: 1111, Adapter: "luid_0x00000000_0x00000001_phys_0", DedicatedBytes: 100},
		{PID: 1111, Adapter: "luid_0x00000000_0x00000002_phys_0", Unreadable: true},
		{PID: 1111, Adapter: "luid_0x00000000_0x00000003_phys_0", Unreadable: true},
	}
	if got := gpuEntriesOf(items); !slices.Equal(got, want) {
		t.Errorf("gpuEntriesOf = %+v, want %+v", got, want)
	}
}
