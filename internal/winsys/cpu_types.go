package winsys

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
)

// CoreCounts holds the counts of the processors of the machine. Windows
// counts two things that are not the same: cores and logical processors.
type CoreCounts struct {
	// Cores is the number of processor cores. A core is one unit of the
	// chip that runs a program. It is not the number of logical processors.
	Cores int
	// LogicalProcessors is the number of logical processors: the places
	// where Windows can run a thread. A core has one of them, or more when
	// it runs several threads at the same time. Task Manager shows this
	// number as "Logical processors".
	LogicalProcessors int
	// Classes holds the number of cores of each efficiency class, from the
	// lowest class to the highest. It has one entry when Windows puts every
	// core in the same class.
	Classes []CoreClass
}

// CoreClass is the cores of one efficiency class.
type CoreClass struct {
	// EfficiencyClass is the number that Windows gives the class. A core of
	// a higher class is faster and uses more power than a core of a lower
	// class. The number says nothing else. A machine whose cores are all
	// alike has the class 0 only.
	EfficiencyClass uint8
	// Cores is the number of cores of the class. It counts cores, not
	// logical processors.
	Cores int
}

// Architecture names a processor architecture by the number that Windows
// writes into the header of a program file for it (IMAGE_FILE_MACHINE).
// Windows can give a number that has no name here.
type Architecture uint16

const (
	// ArchitectureX86 is the 32-bit x86 architecture:
	// IMAGE_FILE_MACHINE_I386.
	ArchitectureX86 Architecture = 0x014C
	// ArchitectureAMD64 is the 64-bit x86 architecture, which Windows calls
	// x64: IMAGE_FILE_MACHINE_AMD64.
	ArchitectureAMD64 Architecture = 0x8664
	// ArchitectureARM64 is the 64-bit Arm architecture:
	// IMAGE_FILE_MACHINE_ARM64.
	ArchitectureARM64 Architecture = 0xAA64
)

// The layout of the buffer that GetLogicalProcessorInformationEx fills. The
// buffer is a row of SYSTEM_LOGICAL_PROCESSOR_INFORMATION_EX records that
// differ in size. Each record starts with its kind and with its own size,
// and the next record starts that many bytes later.
//
// The body of a core record is a PROCESSOR_RELATIONSHIP structure: Flags (1
// byte), EfficiencyClass (1 byte), 20 reserved bytes, GroupCount (2 bytes),
// and then one GROUP_AFFINITY structure for each processor group. A
// GROUP_AFFINITY is a mask with one bit for each logical processor of the
// group, the number of the group (2 bytes) and 6 reserved bytes. The mask has
// the size of a pointer: 8 bytes on a 64-bit Windows, 4 bytes on a 32-bit
// one.
const (
	// relationProcessorCore is the value of LOGICAL_PROCESSOR_RELATIONSHIP
	// for a record that describes one processor core.
	relationProcessorCore = 0

	// recordHeadSize is the size of the two members that every record
	// starts with: Relationship and Size, 4 bytes each.
	recordHeadSize = 8
	// The places of the members of a core record, in bytes from the start
	// of the record.
	coreEfficiencyClassOffset = 9
	coreGroupCountOffset      = 30
	coreGroupMasksOffset      = 32
	// groupAffinityRest is the size of the members of GROUP_AFFINITY that
	// follow the mask.
	groupAffinityRest = 8
)

// processorCore is one core record of the buffer.
type processorCore struct {
	// efficiencyClass is the efficiency class of the core.
	efficiencyClass uint8
	// logicalProcessors is the number of logical processors of the core.
	logicalProcessors int
}

// parseProcessorCores reads the core records of a buffer that
// GetLogicalProcessorInformationEx filled. maskSize is the size of a
// processor mask in bytes: 8 on a 64-bit Windows and 4 on a 32-bit one.
//
// The buffer comes from outside the program, so parseProcessorCores trusts
// no number in it. It compares every size and every count with the bytes
// that are left before it reads them. A record of another kind is passed
// over.
func parseProcessorCores(buffer []byte, maskSize int) ([]processorCore, error) {
	if maskSize != 4 && maskSize != 8 {
		return nil, fmt.Errorf("a processor mask has 4 or 8 bytes, not %d", maskSize)
	}
	var cores []processorCore
	for offset := 0; offset < len(buffer); {
		rest := buffer[offset:]
		if len(rest) < recordHeadSize {
			return nil, fmt.Errorf("the record at byte %d is cut: %d bytes are left, and the head of a record has %d",
				offset, len(rest), recordHeadSize)
		}
		relationship := binary.LittleEndian.Uint32(rest[0:4])
		size := binary.LittleEndian.Uint32(rest[4:8])
		// A size below the head would keep the walk at this record for
		// ever.
		if size < recordHeadSize {
			return nil, fmt.Errorf("the record at byte %d gives its size as %d bytes, and the head of a record has %d",
				offset, size, recordHeadSize)
		}
		if uint64(size) > uint64(len(rest)) {
			return nil, fmt.Errorf("the record at byte %d gives its size as %d bytes, and %d bytes are left",
				offset, size, len(rest))
		}
		// size is not more than len(rest) here, so it fits an int.
		record := rest[:size]
		if relationship == relationProcessorCore {
			core, err := parseCoreRecord(record, maskSize)
			if err != nil {
				return nil, fmt.Errorf("the record at byte %d: %w", offset, err)
			}
			cores = append(cores, core)
		}
		offset += len(record)
	}
	return cores, nil
}

// parseCoreRecord reads one core record. record holds exactly the bytes of
// the record.
func parseCoreRecord(record []byte, maskSize int) (processorCore, error) {
	if len(record) < coreGroupMasksOffset {
		return processorCore{}, fmt.Errorf("a core record has %d bytes, and its fixed part has %d",
			len(record), coreGroupMasksOffset)
	}
	groups := int(binary.LittleEndian.Uint16(record[coreGroupCountOffset:]))
	masks := record[coreGroupMasksOffset:]
	affinitySize := maskSize + groupAffinityRest
	// groups is below 65536 and affinitySize is 16 at most, so the product
	// fits an int.
	if groups*affinitySize > len(masks) {
		return processorCore{}, fmt.Errorf("a core record names %d processor groups, which need %d bytes, and it has %d bytes for them",
			groups, groups*affinitySize, len(masks))
	}
	logical := 0
	for group := range groups {
		mask := masks[group*affinitySize:][:maskSize]
		if maskSize == 8 {
			logical += bits.OnesCount64(binary.LittleEndian.Uint64(mask))
		} else {
			logical += bits.OnesCount32(binary.LittleEndian.Uint32(mask))
		}
	}
	if logical == 0 {
		return processorCore{}, errors.New("a core record names no logical processor")
	}
	return processorCore{efficiencyClass: record[coreEfficiencyClassOffset], logicalProcessors: logical}, nil
}

// countCores adds the core records up. A list without a core is an error: a
// machine that runs a program has one core at least, so a count of zero can
// never be right.
func countCores(cores []processorCore) (CoreCounts, error) {
	if len(cores) == 0 {
		return CoreCounts{}, errors.New("the list of processor cores is empty")
	}
	counts := CoreCounts{Cores: len(cores)}
	perClass := make(map[uint8]int)
	for _, core := range cores {
		counts.LogicalProcessors += core.logicalProcessors
		perClass[core.efficiencyClass]++
	}
	counts.Classes = make([]CoreClass, 0, len(perClass))
	for class, count := range perClass {
		counts.Classes = append(counts.Classes, CoreClass{EfficiencyClass: class, Cores: count})
	}
	slices.SortFunc(counts.Classes, func(a, b CoreClass) int {
		return cmp.Compare(a.EfficiencyClass, b.EfficiencyClass)
	})
	return counts, nil
}
