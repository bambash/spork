package machine

import (
	"fmt"
	"strings"
)

// confirmedDevice names a device on which the field notes were confirmed.
type confirmedDevice struct {
	// maker and model are the texts that the firmware of the device gives
	// to Windows: the Maker and the Model of the profile.
	maker string
	model string
}

// confirmedDevices returns the devices that get the verdict VerdictSpark.
//
// This list is the one place that holds them. A device gets on it when the
// hardware tests pass on it (tools/preflight.ps1 on that device) and the
// entries of docs/field-notes.md were measured again on it. Write the maker
// and the model as the profile of that device shows them. Capital letters
// and spaces at the ends do not count.
//
// A device that is not on the list loses nothing: its verdict is
// VerdictSparkUntested, and Spork runs the same.
func confirmedDevices() []confirmedDevice {
	return []confirmedDevice{
		{maker: "ASUS", model: "ProArt P16 H7607BA"},
	}
}

// isConfirmed reports whether a device is on the list of confirmed devices.
func isConfirmed(device Device) bool {
	for _, confirmed := range confirmedDevices() {
		if strings.EqualFold(strings.TrimSpace(device.Maker), confirmed.maker) &&
			strings.EqualFold(strings.TrimSpace(device.Model), confirmed.model) {
			return true
		}
	}
	return false
}

// sparkReason starts the reason of the two verdicts for an RTX Spark.
const sparkReason = "This machine runs Windows on Arm and has an NVIDIA GPU with a memory share."

// judge gives the verdict about a profile whose other parts are filled in.
//
// An RTX Spark is a machine that runs Windows on Arm and has an NVIDIA GPU
// that reports a memory share. The rule looks at these things in this
// order and stops at the first that fails: Windows, the Arm processor, the
// NVIDIA GPU.
//
// Spork read a fact and it says no: VerdictNotSpark. Spork could not read a
// fact that the verdict needs: VerdictUnknown. That covers Windows that
// cannot be read, and a tool that is missing, failed, timed out or printed
// something else. A caller must never take VerdictUnknown for "no". The one
// reading of the tool that says no is a list without a GPU that reports a
// memory size.
//
// goos is the name of the system. On Linux the reason names Linux and never
// Windows. The rule is the same on every system: Spork reads no RTX Spark
// on Linux, so the verdict is that the machine is not one.
func judge(goos string, profile Profile) Verdict {
	result := func(kind VerdictKind, format string, args ...any) Verdict {
		return Verdict{Kind: kind, Reason: fmt.Sprintf(format, args...)}
	}
	switch {
	case goos == "linux" && profile.Windows == nil:
		return result(VerdictNotSpark, "This system is Linux. Spork does not identify an RTX Spark on Linux.")
	case profile.Windows == nil && profile.WindowsAbsent != nil && profile.WindowsAbsent.Code == AbsentNotSupported:
		return result(VerdictNotSpark, "This system is not Windows. An RTX Spark runs Windows on Arm.")
	case profile.Windows == nil:
		return result(VerdictUnknown, "Spork could not find out whether this is Windows on Arm. %s", absentMessage(profile.WindowsAbsent))
	case profile.Windows.Architecture != ArchARM64:
		return result(VerdictNotSpark, "Windows runs on a processor of the architecture %s here. An RTX Spark has an Arm processor (%s).",
			profile.Windows.Architecture, ArchARM64)
	case profile.GPU == nil && profile.GPUAbsent != nil && profile.GPUAbsent.Code == AbsentNotFound:
		return result(VerdictNotSpark, "This machine has no NVIDIA GPU with a memory share. %s", profile.GPUAbsent.Message)
	case profile.GPU == nil && profile.GPUAbsent != nil && profile.GPUAbsent.Code == AbsentToolMissing:
		return result(VerdictUnknown, "Spork could not find out whether this machine has an NVIDIA GPU with a memory share, because it has no NVIDIA tool. %s", profile.GPUAbsent.Message)
	case profile.GPU == nil:
		return result(VerdictUnknown, "Spork could not find out whether this machine has an NVIDIA GPU with a memory share. %s", absentMessage(profile.GPUAbsent))
	}

	var verdict Verdict
	switch {
	case profile.Device == nil:
		verdict = Verdict{
			Kind:   VerdictSparkUntested,
			Reason: fmt.Sprintf("%s Spork could not find out which device it is, so it cannot say that Spork is tested on it. %s", sparkReason, absentMessage(profile.DeviceAbsent)),
		}
	case isConfirmed(*profile.Device):
		verdict = Verdict{
			Kind:   VerdictSpark,
			Reason: fmt.Sprintf("%s Spork is tested on this device, the %s.", sparkReason, deviceName(*profile.Device)),
		}
	default:
		verdict = Verdict{
			Kind:   VerdictSparkUntested,
			Reason: fmt.Sprintf("%s Spork is not tested on this device, the %s, so a check or a rule of Spork may not fit it.", sparkReason, deviceName(*profile.Device)),
		}
	}
	if others := len(profile.OtherGPUs); others > 0 {
		verdict.Reason += fmt.Sprintf(" The NVIDIA tool lists %d GPUs. Spork uses the one with the largest memory share: %s.",
			others+1, gpuName(*profile.GPU))
	}
	return verdict
}

// absentMessage returns the message of a reason, and a general sentence for
// a profile that holds neither the part nor a reason. Read never makes such
// a profile.
func absentMessage(absent *Absent) string {
	if absent == nil {
		return "The profile does not say why."
	}
	return absent.Message
}

// deviceName names a device for a sentence: the maker and the model, and
// words in the place of a text that the firmware does not give.
func deviceName(device Device) string {
	switch {
	case device.Maker == "" && device.Model == "":
		return "device without a maker and a model in its firmware"
	case device.Maker == "":
		return device.Model
	case device.Model == "":
		return device.Maker + " device without a model in its firmware"
	default:
		return device.Maker + " " + device.Model
	}
}

// gpuName names a GPU for a sentence: its name and its number in the list of
// the NVIDIA tool.
func gpuName(gpu GPU) string {
	if gpu.Name == "" {
		return fmt.Sprintf("the device number %d", gpu.Index)
	}
	return fmt.Sprintf("%s, the device number %d", gpu.Name, gpu.Index)
}
