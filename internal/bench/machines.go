package bench

import (
	"math"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The words of a comparison are in report.go. The rule is the one of the Bench
// page (web/src/pages/bench/benchData.ts). The cases of
// testdata/machine_comparison.json hold both sides to it.

// comparisonKind says how the machines of two results compare.
type comparisonKind string

const (
	sameMachine  comparisonKind = "same"
	otherSetup   comparisonKind = "setup"
	otherMachine comparisonKind = "machine"
)

// machineFact names one fact that a comparison looks at.
type machineFact string

const (
	factDevice     machineFact = "device"
	factGPU        machineFact = "gpu"
	factSystem     machineFact = "system"
	factGPUMemory  machineFact = "gpu_memory"
	factRAM        machineFact = "ram"
	factMemoryKind machineFact = "memory_kind"
)

// sizeTolerance is the part of the larger size by which two sizes can differ
// and still count as equal.
const sizeTolerance = 0.02

// machineComparison is the kind of a comparison, and the facts that differ,
// in the order of the constants above.
type machineComparison struct {
	kind    comparisonKind
	differs []machineFact
}

// machineOf returns the machine of a profile, in the form that a saved run
// records it. The run and the report both use it.
func machineOf(p apitypes.MachineProfile) apitypes.BenchMachine {
	var m apitypes.BenchMachine
	if p.Device != nil {
		m.Maker, m.Product = p.Device.Maker, p.Device.Model
	}
	if p.GPU != nil {
		m.GPU, m.GPUMemoryShareBytes = p.GPU.Name, p.GPU.MemoryShareBytes
		m.DriverVersion = driverVersionOf(p)
	}
	m.OS, m.Arch, m.MemoryKind = p.OS, p.Architecture, p.MemoryKind
	m.WSL2 = wsl2Of(p)
	if p.Memory != nil {
		// The RAM that the system sees. On an RTX Spark it does not include
		// the share of the GPU. Under WSL2 it is the RAM of the virtual machine.
		m.RAMBytes = p.Memory.VisibleBytes
	}
	return m
}

// driverVersionOf returns the driver version that this read of the profile
// gave. It is empty when the devices come from an earlier read, because the
// driver can be updated between the two reads (D1699). The name and the memory
// share of the GPU do not change with the driver, so they stay.
func driverVersionOf(p apitypes.MachineProfile) string {
	if p.GPU == nil || p.DevicesReadAt != nil {
		return ""
	}
	return p.GPU.DriverVersion
}

// compareMachines compares two machines by the rule of the Bench page. A
// fact that one side does not hold is no difference. A different device, GPU,
// architecture or kind of memory makes a different machine. A different
// system or memory on one machine makes a different setup.
func compareMachines(a, b apitypes.BenchMachine) machineComparison {
	differs := []machineFact{}
	var machineDiffers, setupDiffers bool
	add := func(f machineFact, machine bool) {
		differs = append(differs, f)
		if machine {
			machineDiffers = true
		} else {
			setupDiffers = true
		}
	}

	// A device is compared only when both runs name a product. The maker
	// counts when both have one.
	if strings.TrimSpace(a.Product) != "" && strings.TrimSpace(b.Product) != "" {
		makerDiffers := bothDiffer(a.Maker, b.Maker)
		if !sameText(a.Product, b.Product) || makerDiffers {
			add(factDevice, true)
		}
	}
	if bothDiffer(a.GPU, b.GPU) {
		add(factGPU, true)
	}

	// The system is one fact. Its architecture makes a different machine; its
	// OS or WSL2 mark makes a different setup.
	osDiffers := bothDiffer(a.OS, b.OS)
	archDiffers := bothDiffer(a.Arch, b.Arch)
	wsl2Differs := a.WSL2 != nil && b.WSL2 != nil && *a.WSL2 != *b.WSL2
	if osDiffers || archDiffers || wsl2Differs {
		add(factSystem, archDiffers)
	}

	if sizesDiffer(a.GPUMemoryShareBytes, b.GPUMemoryShareBytes) {
		add(factGPUMemory, false)
	}
	if sizesDiffer(a.RAMBytes, b.RAMBytes) {
		add(factRAM, false)
	}

	// A kind that is unknown on either side is not compared: Spork could not
	// tell it.
	kindA := strings.TrimSpace(string(a.MemoryKind))
	kindB := strings.TrimSpace(string(b.MemoryKind))
	unknown := string(apitypes.MachineMemoryUnknown)
	if kindA != "" && kindB != "" && kindA != unknown && kindB != unknown && !sameText(kindA, kindB) {
		add(factMemoryKind, true)
	}

	kind := sameMachine
	switch {
	case machineDiffers:
		kind = otherMachine
	case setupDiffers:
		kind = otherSetup
	}
	return machineComparison{kind: kind, differs: differs}
}

// sameText reports whether two texts are the same, without regard to case and
// to the spaces at their ends. The page compares texts the same way.
func sameText(a, b string) bool {
	// strings.EqualFold folds more letters than the page does, so the texts
	// are lowered here and compared as they are.
	lowerA := strings.ToLower(strings.TrimSpace(a))
	lowerB := strings.ToLower(strings.TrimSpace(b))
	return lowerA == lowerB
}

// bothDiffer reports whether both texts hold a value and the values differ.
// A text that is empty on one side is no difference.
func bothDiffer(a, b string) bool {
	return strings.TrimSpace(a) != "" && strings.TrimSpace(b) != "" && !sameText(a, b)
}

// sizesDiffer reports whether two sizes differ by more than the tolerance of
// the larger one. A size that is not above zero is not compared.
func sizesDiffer(a, b int64) bool {
	if a <= 0 || b <= 0 {
		return false
	}
	fa, fb := float64(a), float64(b)
	return math.Abs(fa-fb) > sizeTolerance*math.Max(fa, fb)
}

// label returns the name of a fact, as the page shows it.
func (f machineFact) label() string {
	switch f {
	case factDevice:
		return "Device"
	case factGPU:
		return "GPU"
	case factSystem:
		return "System"
	case factGPUMemory:
		return "GPU memory"
	case factRAM:
		return "RAM"
	case factMemoryKind:
		return "Kind of memory"
	}
	return string(f)
}

// value returns the value of a fact of a machine, or the words of a missing
// fact.
func (f machineFact) value(m apitypes.BenchMachine, c cleaner) string {
	var v string
	switch f {
	case factDevice:
		v = deviceName(m.Maker, m.Product, c)
	case factGPU:
		v = c.text(m.GPU)
	case factSystem:
		wsl2 := m.WSL2 != nil && *m.WSL2
		v = joinWith(", ", systemName(m.OS, wsl2, c), archName(m.Arch, c))
	case factGPUMemory:
		v, _ = sizeText(m.GPUMemoryShareBytes)
	case factRAM:
		v = ramText(m.RAMBytes, m.WSL2 != nil && *m.WSL2)
	case factMemoryKind:
		v = c.text(string(m.MemoryKind))
	}
	return orText(v, notRecorded)
}

// deviceName names a device. The model alone is written when it already
// starts with the maker.
func deviceName(maker, model string, c cleaner) string {
	if maker != "" && strings.HasPrefix(strings.ToLower(model), strings.ToLower(maker)) {
		return c.text(model)
	}
	return joinWith(" ", c.text(maker), c.text(model))
}

// systemName names a system: Windows, Linux, or Linux under WSL2. Another
// name goes through the cleaner.
func systemName(os string, wsl2 bool, c cleaner) string {
	switch os {
	case apitypes.MachineOSWindows:
		return "Windows"
	case apitypes.MachineOSLinux:
		if wsl2 {
			return "Linux under WSL2"
		}
		return "Linux"
	}
	return c.text(os)
}

// archName names a processor architecture in the words of the report. Another
// name goes through the cleaner.
func archName(arch string, c cleaner) string {
	switch arch {
	case apitypes.MachineArchAMD64:
		return "x86-64"
	case apitypes.MachineArchARM64:
		return "Arm64"
	}
	return c.text(arch)
}

// ramText writes a size of RAM, with the words "in WSL2" under WSL2. It is
// empty for a size that is not above zero.
func ramText(bytes int64, wsl2 bool) string {
	size, ok := sizeText(bytes)
	if !ok {
		return ""
	}
	if wsl2 {
		return size + " in WSL2"
	}
	return size
}

// joinWith joins the parts that are not empty, with the separator.
func joinWith(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
