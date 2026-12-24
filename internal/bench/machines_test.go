package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// machineCase is one case of testdata/machine_comparison.json. The test of the
// Bench page, web/src/pages/bench/benchData.test.ts, reads the same file, so
// the page and the device report judge two machines the same way.
type machineCase struct {
	// Name says what the case compares.
	Name string `json:"name"`
	// First and Second are the machines of two results.
	First  apitypes.BenchMachine `json:"first"`
	Second apitypes.BenchMachine `json:"second"`
	// Kind is "same", "setup" or "machine".
	Kind string `json:"kind"`
	// Differs names the facts that differ, in order.
	Differs []string `json:"differs"`
}

// readMachineCases reads the shared cases. A field with a misspelled name
// fails the test, and so does a file with no case.
func readMachineCases(t testing.TB) []machineCase {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "machine_comparison.json"))
	if err != nil {
		t.Fatalf("open the cases: %v", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var cases []machineCase
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("read the cases: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("the file holds no case")
	}
	return cases
}

// factNames returns the names of the facts in the shared cases.
func factNames(fs []machineFact) []string {
	names := []string{}
	for _, f := range fs {
		names = append(names, string(f))
	}
	return names
}

func TestCompareMachinesReadsTheSharedCases(t *testing.T) {
	for _, tc := range readMachineCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			got := compareMachines(tc.First, tc.Second)
			if string(got.kind) != tc.Kind {
				t.Errorf("kind = %q, want %q", got.kind, tc.Kind)
			}
			if names := factNames(got.differs); !slices.Equal(names, tc.Differs) {
				t.Errorf("differs = %q, want %q", names, tc.Differs)
			}
		})
	}
}

func TestCompareMachinesIsSymmetric(t *testing.T) {
	for _, tc := range readMachineCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			forward := compareMachines(tc.First, tc.Second)
			backward := compareMachines(tc.Second, tc.First)
			if forward.kind != backward.kind || !slices.Equal(factNames(forward.differs), factNames(backward.differs)) {
				t.Errorf("the comparison changes with the sides: %+v and %+v", forward, backward)
			}
		})
	}
}

func TestMachineOf(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	earlier := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		p    apitypes.MachineProfile
		want apitypes.BenchMachine
	}{
		{
			name: "Windows on Arm",
			p: apitypes.MachineProfile{
				OS: apitypes.MachineOSWindows, Architecture: apitypes.MachineArchARM64, MemoryKind: apitypes.MachineMemoryUnified,
				Device: &apitypes.MachineDevice{Maker: "Example Maker", Model: "Example Laptop 14", FirmwareVersion: "1.00"},
				GPU:    &apitypes.MachineGPU{Name: "Example GPU", DriverVersion: "600.01", MemoryShareBytes: 68719476736},
				Memory: &apitypes.MachineMemory{VisibleBytes: 34359738368},
			},
			want: apitypes.BenchMachine{
				Maker: "Example Maker", Product: "Example Laptop 14", GPU: "Example GPU", DriverVersion: "600.01",
				GPUMemoryShareBytes: 68719476736, OS: "windows", Arch: "arm64", WSL2: boolPtr(false),
				RAMBytes: 34359738368, MemoryKind: apitypes.MachineMemoryUnified,
			},
		},
		{
			name: "GPU facts of an earlier read",
			p: apitypes.MachineProfile{
				OS: apitypes.MachineOSWindows, Architecture: apitypes.MachineArchARM64, MemoryKind: apitypes.MachineMemoryUnified,
				GPU:           &apitypes.MachineGPU{Name: "Example GPU", DriverVersion: "600.01", MemoryShareBytes: 68719476736},
				DevicesReadAt: &earlier,
			},
			want: apitypes.BenchMachine{
				GPU: "Example GPU", GPUMemoryShareBytes: 68719476736, OS: "windows", Arch: "arm64",
				WSL2: boolPtr(false), MemoryKind: apitypes.MachineMemoryUnified,
			},
		},
		{
			name: "Linux",
			p: apitypes.MachineProfile{
				OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
				Linux: &apitypes.MachineLinux{Kernel: "6.8.0"},
			},
			want: apitypes.BenchMachine{OS: "linux", Arch: "amd64", WSL2: boolPtr(false), MemoryKind: apitypes.MachineMemoryDiscrete},
		},
		{
			name: "Linux under WSL2 without a device",
			p: apitypes.MachineProfile{
				OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
				Linux: &apitypes.MachineLinux{Kernel: "5.15.167", WSL2: true},
			},
			want: apitypes.BenchMachine{OS: "linux", Arch: "amd64", WSL2: boolPtr(true), MemoryKind: apitypes.MachineMemoryDiscrete},
		},
		{
			name: "Linux without a kernel",
			p: apitypes.MachineProfile{
				OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, Linux: &apitypes.MachineLinux{},
			},
			want: apitypes.BenchMachine{OS: "linux", Arch: "amd64"},
		},
		{
			name: "an empty profile",
			want: apitypes.BenchMachine{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := machineOf(tt.p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("machineOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestARunWithoutADriverVersionIsOfTheSameMachine checks that a run whose GPU
// facts came from an earlier read still matches the other runs of its machine.
func TestARunWithoutADriverVersionIsOfTheSameMachine(t *testing.T) {
	profile := apitypes.MachineProfile{
		OS: apitypes.MachineOSWindows, Architecture: apitypes.MachineArchARM64, MemoryKind: apitypes.MachineMemoryUnified,
		Device: &apitypes.MachineDevice{Maker: "Example Maker", Model: "Example Laptop 14"},
		GPU:    &apitypes.MachineGPU{Name: "Example GPU", DriverVersion: "600.01", MemoryShareBytes: 68719476736},
	}
	fresh := machineOf(profile)
	earlier := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	profile.DevicesReadAt = &earlier
	kept := machineOf(profile)
	if fresh.DriverVersion != "600.01" || kept.DriverVersion != "" {
		t.Fatalf("driver versions = %q and %q, want 600.01 and none", fresh.DriverVersion, kept.DriverVersion)
	}
	if got := compareMachines(fresh, kept); got.kind != sameMachine || len(got.differs) != 0 {
		t.Errorf("comparison = %+v, want the same machine", got)
	}
}

func TestSystemAndArchitectureNames(t *testing.T) {
	c := newCleaner(privateTest)
	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "Windows", got: systemName("windows", false, c), want: "Windows"},
		{name: "Linux", got: systemName("linux", false, c), want: "Linux"},
		{name: "Linux under WSL2", got: systemName("linux", true, c), want: "Linux under WSL2"},
		{name: "x86-64", got: archName("amd64", c), want: "x86-64"},
		{name: "Arm64", got: archName("arm64", c), want: "Arm64"},
		{name: "a system that is a path", got: systemName("/"+"opt"+"/x", false, c), want: withheld},
		{name: "an architecture that is a path", got: archName(`C:`+sep+`x`, c), want: withheld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}
