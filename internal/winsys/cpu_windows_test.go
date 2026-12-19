package winsys

import (
	"encoding/binary"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A value that Windows does not hold reads as an empty text without an
// error, and so does a wrong value name in the code. The hardware that this
// test runs on has the value, so an empty text fails the test.
func TestProcessorName(t *testing.T) {
	needHardware(t)

	name, err := ProcessorName()
	if err != nil {
		t.Fatalf("ProcessorName: %v", err)
	}
	if isBlank(name) {
		t.Errorf("ProcessorName = %q, want the name of the processor", name)
	}
	t.Logf("processor name: %q", name)
}

func TestProcessorCores(t *testing.T) {
	needHardware(t)

	counts, err := ProcessorCores()
	if err != nil {
		t.Fatalf("ProcessorCores: %v", err)
	}
	if counts.Cores < 1 {
		t.Errorf("Cores = %d, want 1 or more", counts.Cores)
	}
	if counts.LogicalProcessors < counts.Cores {
		t.Errorf("LogicalProcessors = %d, less than Cores = %d", counts.LogicalProcessors, counts.Cores)
	}
	if len(counts.Classes) == 0 {
		t.Error("Classes is empty")
	}
	inClasses := 0
	for i, class := range counts.Classes {
		if class.Cores < 1 {
			t.Errorf("class %d has %d cores", class.EfficiencyClass, class.Cores)
		}
		if i > 0 && class.EfficiencyClass <= counts.Classes[i-1].EfficiencyClass {
			t.Errorf("the classes are not in rising order: %+v", counts.Classes)
		}
		inClasses += class.Cores
		t.Logf("efficiency class %d: %d cores", class.EfficiencyClass, class.Cores)
	}
	if inClasses != counts.Cores {
		t.Errorf("the classes hold %d cores, and Cores is %d", inClasses, counts.Cores)
	}

	// A second source for the logical processors: Windows counts them
	// itself. The masks add up to that count only when the parser reads
	// each mask at the right place and with the right size.
	//
	// allProcessorGroups is ALL_PROCESSOR_GROUPS in the Windows header.
	const allProcessorGroups = 0xFFFF
	if active := windows.GetActiveProcessorCount(allProcessorGroups); int(active) != counts.LogicalProcessors {
		t.Errorf("LogicalProcessors = %d, and GetActiveProcessorCount reports %d", counts.LogicalProcessors, active)
	}
	t.Logf("%d cores, %d logical processors, %d efficiency classes",
		counts.Cores, counts.LogicalProcessors, len(counts.Classes))
}

// Windows writes the size of each record into the record. The test compares
// that size with the size that follows from the layout in cpu_types.go: the
// fixed part and one GROUP_AFFINITY for each group. A wrong offset or a
// wrong mask size in that layout gives another size.
func TestProcessorCoreRecordLayout(t *testing.T) {
	needHardware(t)

	buffer, err := processorCoreRecords()
	if err != nil {
		t.Fatalf("GetLogicalProcessorInformationEx: %v", err)
	}
	if len(buffer) == 0 {
		t.Fatal("GetLogicalProcessorInformationEx wrote no record")
	}
	affinitySize := int(unsafe.Sizeof(uintptr(0))) + groupAffinityRest
	records := 0
	for offset := 0; offset < len(buffer); records++ {
		rest := buffer[offset:]
		if len(rest) < coreGroupMasksOffset {
			t.Fatalf("record %d: %d bytes are left, less than the fixed part of a core record", records, len(rest))
		}
		relationship := binary.LittleEndian.Uint32(rest[0:4])
		size := int(binary.LittleEndian.Uint32(rest[4:8]))
		if relationship != relationProcessorCore {
			t.Errorf("record %d has the kind %d, want only core records", records, relationship)
		}
		groups := int(binary.LittleEndian.Uint16(rest[coreGroupCountOffset:]))
		if want := coreGroupMasksOffset + groups*affinitySize; size != want {
			t.Fatalf("record %d has %d bytes and %d groups, and the layout gives %d bytes", records, size, groups, want)
		}
		offset += size
	}
	t.Logf("%d core records in %d bytes", records, len(buffer))
}

func TestProcessorArchitecture(t *testing.T) {
	needHardware(t)

	architecture, err := ProcessorArchitecture()
	if err != nil {
		t.Fatalf("ProcessorArchitecture: %v", err)
	}
	// A program that is built for Arm runs on an Arm processor only. A
	// program for another architecture can run on Arm too, so the test knows
	// the answer only for an Arm build.
	if runtime.GOARCH == "arm64" && architecture != ArchitectureARM64 {
		t.Errorf("ProcessorArchitecture = %#04x in a program for arm64, want ArchitectureARM64 (%#04x)",
			uint16(architecture), uint16(ArchitectureARM64))
	}
	t.Logf("processor architecture: %#04x; the program is built for %s", uint16(architecture), runtime.GOARCH)
}
