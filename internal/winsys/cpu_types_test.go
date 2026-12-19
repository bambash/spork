package winsys

import (
	"encoding/binary"
	"slices"
	"testing"
)

// The signature of every exported function of the processor bindings. The
// file has no build constraint, so it compiles against the Windows code and
// against the code for other systems. When a function is missing on one
// side, or has another signature there, the tests of that side do not
// compile.
var (
	_ func() (string, error)       = ProcessorName
	_ func() (CoreCounts, error)   = ProcessorCores
	_ func() (Architecture, error) = ProcessorArchitecture
)

// The counts, classes and masks in this file are invented.

// filler is the value of every byte of a test record that the parser must
// not read: the flags, the reserved bytes and the group numbers.
const filler = 0xEE

// coreRecord builds one core record as Windows writes it: the head, the
// fixed part, and one GROUP_AFFINITY structure for each mask.
func coreRecord(class uint8, maskSize int, masks ...uint64) []byte {
	affinitySize := maskSize + groupAffinityRest
	record := make([]byte, coreGroupMasksOffset+len(masks)*affinitySize)
	for i := range record {
		record[i] = filler
	}
	binary.LittleEndian.PutUint32(record[0:], relationProcessorCore)
	binary.LittleEndian.PutUint32(record[4:], uint32(len(record)))
	record[coreEfficiencyClassOffset] = class
	binary.LittleEndian.PutUint16(record[coreGroupCountOffset:], uint16(len(masks)))
	for i, mask := range masks {
		at := record[coreGroupMasksOffset+i*affinitySize:]
		if maskSize == 8 {
			binary.LittleEndian.PutUint64(at, mask)
		} else {
			binary.LittleEndian.PutUint32(at, uint32(mask))
		}
	}
	return record
}

// otherRecord builds a record of another kind, with a body that the parser
// must pass over.
func otherRecord(relationship uint32, size int) []byte {
	record := make([]byte, size)
	for i := range record {
		record[i] = filler
	}
	binary.LittleEndian.PutUint32(record[0:], relationship)
	binary.LittleEndian.PutUint32(record[4:], uint32(size))
	return record
}

// withSize returns a copy of a record whose size field holds another
// number.
func withSize(record []byte, size uint32) []byte {
	changed := slices.Clone(record)
	binary.LittleEndian.PutUint32(changed[4:], size)
	return changed
}

// withGroupCount returns a copy of a core record whose group count holds
// another number.
func withGroupCount(record []byte, groups uint16) []byte {
	changed := slices.Clone(record)
	binary.LittleEndian.PutUint16(changed[coreGroupCountOffset:], groups)
	return changed
}

func TestParseProcessorCores(t *testing.T) {
	// relationCache is the value of LOGICAL_PROCESSOR_RELATIONSHIP for a
	// cache record.
	const relationCache = 2
	tests := []struct {
		name     string
		buffer   []byte
		maskSize int
		want     []processorCore
	}{
		{
			name:     "an empty buffer",
			buffer:   nil,
			maskSize: 8,
			want:     nil,
		},
		{
			name:     "one core with one logical processor",
			buffer:   coreRecord(0, 8, 0b1),
			maskSize: 8,
			want:     []processorCore{{0, 1}},
		},
		{
			name:     "a core that runs two threads",
			buffer:   coreRecord(0, 8, 0b1100),
			maskSize: 8,
			want:     []processorCore{{0, 2}},
		},
		{
			name: "cores of two classes",
			buffer: slices.Concat(
				coreRecord(1, 8, 0b001),
				coreRecord(0, 8, 0b010),
				coreRecord(1, 8, 0b100)),
			maskSize: 8,
			want:     []processorCore{{1, 1}, {0, 1}, {1, 1}},
		},
		{
			name: "a record of another kind between two cores",
			buffer: slices.Concat(
				coreRecord(3, 8, 0b01),
				otherRecord(relationCache, 52),
				coreRecord(2, 8, 0b10)),
			maskSize: 8,
			want:     []processorCore{{3, 1}, {2, 1}},
		},
		{
			name:     "a record of another kind that is only a head",
			buffer:   slices.Concat(otherRecord(relationCache, recordHeadSize), coreRecord(0, 8, 0b1)),
			maskSize: 8,
			want:     []processorCore{{0, 1}},
		},
		{
			name:     "a core with processors in two groups",
			buffer:   coreRecord(0, 8, 1<<63, 0b1),
			maskSize: 8,
			want:     []processorCore{{0, 2}},
		},
		{
			name:     "every bit of a mask",
			buffer:   coreRecord(0, 8, ^uint64(0)),
			maskSize: 8,
			want:     []processorCore{{0, 64}},
		},
		{
			name:     "the highest class",
			buffer:   coreRecord(255, 8, 0b1),
			maskSize: 8,
			want:     []processorCore{{255, 1}},
		},
		{
			name:     "masks of 32 bits",
			buffer:   slices.Concat(coreRecord(2, 4, 0b101), coreRecord(0, 4, 1<<31)),
			maskSize: 4,
			want:     []processorCore{{2, 2}, {0, 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseProcessorCores(tt.buffer, tt.maskSize)
			if err != nil {
				t.Fatalf("parseProcessorCores: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("parseProcessorCores = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseProcessorCoresRefusesABadBuffer(t *testing.T) {
	core := coreRecord(1, 8, 0b11)
	twoCores := slices.Concat(core, coreRecord(0, 8, 0b100))
	tests := []struct {
		name     string
		buffer   []byte
		maskSize int
	}{
		{"a buffer that is cut inside the head of the first record", core[:5], 8},
		{"a buffer that is cut inside the fixed part of the first record", core[:20], 8},
		{"a buffer that is cut inside the mask of the first record", core[:40], 8},
		{"a buffer that is cut inside the head of the second record", twoCores[:len(core)+3], 8},
		{"a buffer that is cut inside the second record", twoCores[:len(twoCores)-1], 8},
		{"a size field of zero", withSize(core, 0), 8},
		{"a size field below the size of the head", withSize(core, recordHeadSize-1), 8},
		{"a size field one above the bytes that are left", withSize(core, uint32(len(core))+1), 8},
		{"a size field of the largest number", withSize(core, 0xFFFFFFFF), 8},
		{"a size field that cuts the record inside its fixed part", withSize(core, coreGroupMasksOffset-1), 8},
		{"a size field that cuts the record inside its mask", withSize(core, uint32(len(core))-1), 8},
		{"a size field that is right for the first record and wrong for the second",
			slices.Concat(core, withSize(core, uint32(len(core))+8)), 8},
		{"a group count above the masks that the record holds", withGroupCount(core, 2), 8},
		{"a group count of the largest number", withGroupCount(core, 0xFFFF), 8},
		{"a group count of zero", withGroupCount(core, 0), 8},
		{"a mask without a bit", coreRecord(0, 8, 0), 8},
		{"masks of 64 bits that are read as masks of 32 bits, and the low half is empty", coreRecord(0, 8, 1<<40), 4},
		{"a record with a mask of 32 bits that is read as a record with a mask of 64 bits", coreRecord(0, 4, 0b1), 8},
		{"a mask size of zero", core, 0},
		{"a mask size of 16 bytes", core, 16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := parseProcessorCores(tt.buffer, tt.maskSize); err == nil {
				t.Errorf("parseProcessorCores = %+v, and no error", got)
			}
		})
	}
}

// A buffer that is cut at any byte gives an error, or the cores before the
// cut when the cut is between two records. It never gives a core from bytes
// that are not there.
func TestParseProcessorCoresWithEveryCut(t *testing.T) {
	records := [][]byte{
		coreRecord(1, 8, 0b11),
		otherRecord(4, 24),
		coreRecord(0, 8, 0b100, 0b1),
		coreRecord(0, 8, 0b1000),
	}
	buffer := slices.Concat(records...)
	// coresBefore maps the offset of the end of each record to the number
	// of core records up to there.
	coresBefore := map[int]int{0: 0}
	offset, cores := 0, 0
	for _, record := range records {
		offset += len(record)
		if binary.LittleEndian.Uint32(record) == relationProcessorCore {
			cores++
		}
		coresBefore[offset] = cores
	}
	for cut := 0; cut <= len(buffer); cut++ {
		got, err := parseProcessorCores(buffer[:cut:cut], 8)
		want, between := coresBefore[cut]
		switch {
		case between && err != nil:
			t.Errorf("cut at byte %d, between two records: %v", cut, err)
		case between && len(got) != want:
			t.Errorf("cut at byte %d, between two records: %d cores, want %d", cut, len(got), want)
		case !between && err == nil:
			t.Errorf("cut at byte %d, inside a record: %d cores and no error", cut, len(got))
		}
	}
}

// The parser must hold for any bytes: it returns an error or cores, and it
// never reads outside the buffer. Without the -fuzz flag the test runs the
// buffers that are listed here.
func FuzzParseProcessorCores(f *testing.F) {
	core := coreRecord(1, 8, 0b11)
	f.Add([]byte{}, true)
	f.Add(core, true)
	f.Add(core, false)
	f.Add(slices.Concat(core, otherRecord(2, 52), coreRecord(0, 8, 0b100)), true)
	f.Add(coreRecord(0, 4, 0b1), false)
	f.Add(withSize(core, 0), true)
	f.Add(withSize(core, 0xFFFFFFFF), true)
	f.Add(withGroupCount(core, 0xFFFF), true)
	f.Add(core[:len(core)-1], true)
	f.Fuzz(func(t *testing.T, buffer []byte, wide bool) {
		maskSize := 4
		if wide {
			maskSize = 8
		}
		// The capacity ends with the length, so a read past the end is a
		// read outside the slice.
		cores, err := parseProcessorCores(buffer[:len(buffer):len(buffer)], maskSize)
		if err != nil {
			if cores != nil {
				t.Errorf("an error and %d cores", len(cores))
			}
			return
		}
		// The smallest core record has its fixed part and one mask.
		smallest := coreGroupMasksOffset + maskSize + groupAffinityRest
		if len(cores) > len(buffer)/smallest {
			t.Errorf("%d cores from %d bytes, and a core record has %d bytes at least", len(cores), len(buffer), smallest)
		}
		for _, core := range cores {
			if core.logicalProcessors < 1 {
				t.Errorf("a core with %d logical processors", core.logicalProcessors)
			}
		}
	})
}

func TestCountCores(t *testing.T) {
	tests := []struct {
		name  string
		cores []processorCore
		want  CoreCounts
	}{
		{
			name:  "one core",
			cores: []processorCore{{0, 1}},
			want:  CoreCounts{Cores: 1, LogicalProcessors: 1, Classes: []CoreClass{{0, 1}}},
		},
		{
			name:  "cores of one class that run two threads each",
			cores: []processorCore{{0, 2}, {0, 2}, {0, 2}},
			want:  CoreCounts{Cores: 3, LogicalProcessors: 6, Classes: []CoreClass{{0, 3}}},
		},
		{
			name:  "two classes, listed with the higher class first",
			cores: []processorCore{{1, 1}, {1, 1}, {1, 1}, {0, 1}, {0, 1}},
			want:  CoreCounts{Cores: 5, LogicalProcessors: 5, Classes: []CoreClass{{0, 2}, {1, 3}}},
		},
		{
			name:  "three classes in no order, and one class with two threads for each core",
			cores: []processorCore{{2, 1}, {0, 1}, {5, 2}, {0, 1}, {2, 1}, {0, 1}},
			want:  CoreCounts{Cores: 6, LogicalProcessors: 7, Classes: []CoreClass{{0, 3}, {2, 2}, {5, 1}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := countCores(tt.cores)
			if err != nil {
				t.Fatalf("countCores: %v", err)
			}
			if got.Cores != tt.want.Cores || got.LogicalProcessors != tt.want.LogicalProcessors ||
				!slices.Equal(got.Classes, tt.want.Classes) {
				t.Errorf("countCores = %+v, want %+v", got, tt.want)
			}
			total := 0
			for _, class := range got.Classes {
				total += class.Cores
			}
			if total != got.Cores {
				t.Errorf("the classes hold %d cores, and Cores is %d", total, got.Cores)
			}
		})
	}
}

// A count of zero can never be right, so it must not come back as a value.
func TestCountCoresRefusesAnEmptyList(t *testing.T) {
	for _, cores := range [][]processorCore{nil, {}} {
		if got, err := countCores(cores); err == nil {
			t.Errorf("countCores(%v) = %+v, and no error", cores, got)
		}
	}
}
