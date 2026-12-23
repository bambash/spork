package machine

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/bambash/spork/internal/api/apitypes"
)

// VerdictRTXLinux is apitypes.MachineVerdictRTXLinux.
const VerdictRTXLinux = apitypes.MachineVerdictRTXLinux

// VerdictSparkWSL2 is apitypes.MachineVerdictSparkWSL2.
const VerdictSparkWSL2 = apitypes.MachineVerdictSparkWSL2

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
// Windows, and the verdict comes from judgeLinux: an RTX Spark under WSL2 gets
// VerdictSparkWSL2 (D1573).
func judge(goos string, profile Profile) Verdict { return judgeOn(goos, profile.Architecture, profile) }

// judgeOn is judge with the processor architecture given. The architecture
// of the profile is the one that the reader saw: runtime.GOARCH on a real
// system, and the fake architecture of a test.
func judgeOn(goos, goarch string, profile Profile) Verdict {
	result := func(kind VerdictKind, format string, args ...any) Verdict {
		return Verdict{Kind: kind, Reason: fmt.Sprintf(format, args...)}
	}
	switch {
	case goos == "linux" && profile.Windows == nil:
		return judgeLinux(goarch, profile)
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
	return withOtherGPUs(verdict, profile)
}

// withOtherGPUs adds to the reason of a verdict that the NVIDIA tool lists
// more than one GPU, and which one Spork uses. The reason is unchanged on a
// machine with one GPU.
func withOtherGPUs(verdict Verdict, profile Profile) Verdict {
	if others := len(profile.OtherGPUs); others > 0 {
		verdict.Reason += fmt.Sprintf(" The NVIDIA tool lists %d GPUs. Spork uses the one with the largest memory share: %s.",
			others+1, gpuName(*profile.GPU))
	}
	return verdict
}

// judgeLinux gives the verdict of a Linux system. Linux on x86-64 with an
// NVIDIA GPU that has RTX in its name is VerdictRTXLinux. Linux on Arm64 is
// judged by judgeLinuxARM. Every other Linux system is VerdictNotSpark.
func judgeLinux(goarch string, profile Profile) Verdict {
	switch {
	case goarch == ArchARM64:
		return judgeLinuxARM(profile)
	case goarch != ArchAMD64:
		return Verdict{Kind: VerdictNotSpark, Reason: fmt.Sprintf(
			"This system is Linux on a processor of the architecture %s. An RTX Spark has an Arm processor (%s).", goarch, ArchARM64)}
	case profile.GPU == nil:
		return Verdict{Kind: VerdictNotSpark, Reason: fmt.Sprintf("This system is Linux. Spork found no NVIDIA RTX GPU. %s", absentMessage(profile.GPUAbsent))}
	}
	rtx, ok := rtxGPU(profile)
	if !ok {
		return Verdict{Kind: VerdictNotSpark, Reason: fmt.Sprintf("This system is Linux, and its NVIDIA GPU is not an RTX GPU: %s.", gpuName(*profile.GPU))}
	}
	verdict := Verdict{Kind: VerdictRTXLinux,
		Reason: fmt.Sprintf("This system is Linux x86-64 with an NVIDIA RTX GPU: %s.", gpuName(rtx))}
	return withOtherGPUs(verdict, profile)
}

// judgeLinuxARM gives the verdict of Linux on Arm64 (D1573). WSL2 on Arm64
// runs on Windows on Arm, and the name of the GPU says RTX Spark. Both are
// needed: WSL2 shows Linux no name of the device, and another NVIDIA GPU can
// be in an Arm64 machine. A fact that could not be read gives VerdictUnknown,
// never a no.
func judgeLinuxARM(profile Profile) Verdict {
	result := func(kind VerdictKind, format string, args ...any) Verdict {
		return Verdict{Kind: kind, Reason: fmt.Sprintf(format, args...)}
	}
	wsl2 := profile.Linux != nil && profile.Linux.WSL2
	named := profile.GPU != nil && isRTXSparkName(profile.GPU.Name)
	switch {
	case !wsl2 && named:
		return result(VerdictUnknown, "This system is Linux on Arm64 without WSL2, and its GPU is %s. Nobody has tried Spork on such a system.", gpuName(*profile.GPU))
	case !wsl2:
		return result(VerdictNotSpark, "This system is Linux on Arm64 without WSL2. Nobody has tried Spork on such a system.")
	case profile.GPU == nil && profile.GPUAbsent != nil && profile.GPUAbsent.Code == AbsentNotFound:
		return result(VerdictNotSpark, "This system is Linux on Arm64 under WSL2, and it has no NVIDIA GPU. %s", profile.GPUAbsent.Message)
	case profile.GPU == nil:
		return result(VerdictUnknown, "This system is Linux on Arm64 under WSL2. Spork could not find out which GPU it has. %s", absentMessage(profile.GPUAbsent))
	case !named:
		return result(VerdictUnknown, "This system is Linux on Arm64 under WSL2. Its GPU is %s, and that name does not say RTX Spark.", gpuName(*profile.GPU))
	}
	return withOtherGPUs(result(VerdictSparkWSL2, "This system is Linux on Arm64 under WSL2, and its GPU is %s.", gpuName(*profile.GPU)), profile)
}

// isRTXSparkName reports whether a GPU name holds the words "RTX Spark" next
// to each other. Letters count without regard to case. A name such as
// "RTX Sparkle" does not count.
func isRTXSparkName(name string) bool {
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for i := 0; i+1 < len(words); i++ {
		if strings.EqualFold(words[i], "RTX") && strings.EqualFold(words[i+1], "Spark") {
			return true
		}
	}
	return false
}

// rtxGPU returns the GPU of the profile whose name has the word RTX: the GPU
// that Spork uses first, then the others. It returns false without one. It
// looks at whole words, so a name that holds the letters inside another word
// does not count.
func rtxGPU(profile Profile) (GPU, bool) {
	candidates := []GPU{}
	if profile.GPU != nil {
		candidates = append(candidates, *profile.GPU)
	}
	candidates = append(candidates, profile.OtherGPUs...)
	for _, gpu := range candidates {
		for word := range strings.FieldsFuncSeq(gpu.Name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if strings.EqualFold(word, "RTX") {
				return gpu, true
			}
		}
	}
	return GPU{}, false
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
