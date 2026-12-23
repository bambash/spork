package machine

import (
	"strings"
	"testing"
)

func TestJudge(t *testing.T) {
	spark := func(change func(*Profile)) Profile {
		profile := Profile{
			Device:  &Device{Maker: "ASUS", Model: "ProArt P16 H7607BA"},
			Windows: &Windows{Architecture: ArchARM64},
			GPU:     ptr(referenceGPU()),
		}
		if change != nil {
			change(&profile)
		}
		return profile
	}
	tests := []struct {
		name    string
		profile Profile
		want    VerdictKind
		reason  []string
	}{
		{name: "the confirmed device", profile: spark(nil), want: VerdictSpark, reason: []string{"tested on this device"}},
		{name: "the confirmed device in other letters", want: VerdictSpark,
			profile: spark(func(p *Profile) { p.Device = &Device{Maker: " asus ", Model: "PROART p16 h7607ba"} })},
		{name: "another device", want: VerdictSparkUntested, reason: []string{"not tested", "Example Maker Example Laptop"},
			profile: spark(func(p *Profile) { p.Device = &Device{Maker: "Example Maker", Model: "Example Laptop"} })},
		{name: "the same maker and another model", want: VerdictSparkUntested,
			profile: spark(func(p *Profile) { p.Device.Model = "Other Model" })},
		{name: "a device that is not named", want: VerdictSparkUntested, reason: []string{"could not find out which device"},
			profile: spark(func(p *Profile) {
				p.Device = nil
				p.DeviceAbsent = &Absent{Code: AbsentReadFailed, Message: "Example reason."}
			})},
		{name: "two GPUs", want: VerdictSpark, reason: []string{"lists 2 GPUs", "uses the one with the largest memory share", "NVIDIA RTX Spark N1X"},
			profile: spark(func(p *Profile) { p.OtherGPUs = []GPU{{Index: 3, Name: "Example GPU", MemoryShareBytes: gib}} })},
		{name: "not Windows", want: VerdictNotSpark, reason: []string{"not Windows"},
			profile: Profile{WindowsAbsent: &Absent{Code: AbsentNotSupported, Message: "Example."}}},
		{name: "Windows cannot be read", want: VerdictUnknown, reason: []string{"could not find out whether this is Windows on Arm", "Example reason."},
			profile: Profile{WindowsAbsent: &Absent{Code: AbsentReadFailed, Message: "Example reason."}}},
		{name: "Windows on x64", want: VerdictNotSpark, reason: []string{"amd64", "Arm processor"},
			profile: spark(func(p *Profile) { p.Windows.Architecture = ArchAMD64 })},
		{name: "Windows on another architecture", want: VerdictNotSpark, reason: []string{"0x01c4"},
			profile: spark(func(p *Profile) { p.Windows.Architecture = "0x01c4" })},
		{name: "no tool", want: VerdictUnknown, reason: []string{"no NVIDIA tool", "could not find out"},
			profile: spark(func(p *Profile) {
				p.GPU = nil
				p.GPUAbsent = &Absent{Code: AbsentToolMissing, Message: "Example."}
			})},
		{name: "no GPU in the list", want: VerdictNotSpark, reason: []string{"no NVIDIA GPU with a memory share"},
			profile: spark(func(p *Profile) {
				p.GPU = nil
				p.GPUAbsent = &Absent{Code: AbsentNotFound, Message: "Example."}
			})},
		{name: "a tool that fails", want: VerdictUnknown, reason: []string{"could not find out whether", "Example reason."},
			profile: spark(func(p *Profile) {
				p.GPU = nil
				p.GPUAbsent = &Absent{Code: AbsentToolFailed, Message: "Example reason."}
			})},
		{name: "a profile with no reason", want: VerdictUnknown, reason: []string{"does not say why"},
			profile: spark(func(p *Profile) { p.GPU = nil })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judge("windows", tt.profile)
			if got.Kind != tt.want {
				t.Errorf("Kind = %q, want %q (%s)", got.Kind, tt.want, got.Reason)
			}
			for _, part := range tt.reason {
				if !strings.Contains(got.Reason, part) {
					t.Errorf("Reason = %q, want it to hold %q", got.Reason, part)
				}
			}
			checkMessage(t, got.Reason)
		})
	}
}

// The first thing that is missing names the reason: Windows comes before the
// architecture, and the architecture before the tool.
func TestJudgeNamesTheFirstMissingThing(t *testing.T) {
	profile := Profile{
		WindowsAbsent: &Absent{Code: AbsentNotSupported},
		GPUAbsent:     &Absent{Code: AbsentToolMissing},
	}
	if got := judge("windows", profile); !strings.Contains(got.Reason, "not Windows") {
		t.Errorf("Reason = %q, want the reason about Windows", got.Reason)
	}
	profile = Profile{
		Windows:   &Windows{Architecture: ArchAMD64},
		GPUAbsent: &Absent{Code: AbsentToolMissing},
	}
	if got := judge("windows", profile); !strings.Contains(got.Reason, "architecture") {
		t.Errorf("Reason = %q, want the reason about the architecture", got.Reason)
	}
}

func TestTheListOfConfirmedDevices(t *testing.T) {
	devices := confirmedDevices()
	if len(devices) != 1 || devices[0].maker != "ASUS" || devices[0].model != "ProArt P16 H7607BA" {
		t.Errorf("confirmedDevices = %+v, want the reference machine only", devices)
	}
}

func TestDeviceName(t *testing.T) {
	tests := []struct {
		device Device
		want   string
	}{
		{Device{Maker: "A", Model: "B"}, "A B"},
		{Device{Model: "B"}, "B"},
		{Device{Maker: "A"}, "A device without a model in its firmware"},
		{Device{}, "device without a maker and a model in its firmware"},
	}
	for _, tt := range tests {
		if got := deviceName(tt.device); got != tt.want {
			t.Errorf("deviceName(%+v) = %q, want %q", tt.device, got, tt.want)
		}
	}
}

// Every kind of tool failure is "could not find out", and only a list
// without a GPU is "no".
func TestJudgeSeparatesUnknownFromNo(t *testing.T) {
	for code, want := range map[AbsentCode]VerdictKind{
		AbsentToolMissing: VerdictUnknown,
		AbsentToolFailed:  VerdictUnknown,
		AbsentTimedOut:    VerdictUnknown,
		AbsentBadOutput:   VerdictUnknown,
		AbsentReadFailed:  VerdictUnknown,
		AbsentNotFound:    VerdictNotSpark,
	} {
		profile := Profile{
			Windows:   &Windows{Architecture: ArchARM64},
			GPUAbsent: &Absent{Code: code, Message: "Example."},
		}
		if got := judge("windows", profile); got.Kind != want {
			t.Errorf("a GPU that is missing with the code %q gives %q, want %q", code, got.Kind, want)
		}
	}
}

// On Linux a profile without Windows gets the reason about Linux, and the
// kind of the reason about Windows.
func TestJudgeOnLinuxNamesLinux(t *testing.T) {
	profile := Profile{
		WindowsAbsent: &Absent{Code: AbsentNotSupported, Message: "Spork does not read this part of the profile on Linux."},
		GPUAbsent:     &Absent{Code: AbsentToolMissing},
	}
	got := judge("linux", profile)
	if got.Kind != VerdictNotSpark {
		t.Errorf("Kind = %q, want %q", got.Kind, VerdictNotSpark)
	}
	if !strings.Contains(got.Reason, "Linux") || strings.Contains(got.Reason, "Windows") {
		t.Errorf("Reason = %q, want the reason about Linux and no word about Windows", got.Reason)
	}
	checkMessage(t, got.Reason)
}

// TestJudgeOnLinux gives the verdict of a Linux system from its architecture
// and its GPUs. An RTX GPU on x86-64 gives VerdictRTXLinux, and every other system
// keeps VerdictNotSpark.
func TestJudgeOnLinux(t *testing.T) {
	linux := func(change func(*Profile)) Profile {
		profile := Profile{
			WindowsAbsent: &Absent{Code: AbsentNotSupported, Message: "Example."},
			GPU:           &GPU{Index: 0, Name: "NVIDIA GeForce RTX 5080", DriverVersion: "590.10", MemoryShareBytes: 16 * gib},
		}
		if change != nil {
			change(&profile)
		}
		return profile
	}
	tests := []struct {
		name    string
		goarch  string
		profile Profile
		want    VerdictKind
		reason  []string
	}{
		{name: "an RTX GPU on x86-64", goarch: ArchAMD64, want: VerdictRTXLinux,
			profile: linux(nil), reason: []string{"Linux x86-64", "NVIDIA GeForce RTX 5080"}},
		{name: "an RTX GPU in the other GPUs", goarch: ArchAMD64, want: VerdictRTXLinux,
			profile: linux(func(p *Profile) {
				p.GPU.Name = "NVIDIA Example Card"
				p.OtherGPUs = []GPU{{Index: 1, Name: "NVIDIA GeForce RTX 4090", MemoryShareBytes: 24 * gib}}
			}), reason: []string{"NVIDIA GeForce RTX 4090", "lists 2 GPUs"}},
		{name: "two GPUs, the RTX one is first", goarch: ArchAMD64, want: VerdictRTXLinux,
			profile: linux(func(p *Profile) {
				p.OtherGPUs = []GPU{{Index: 1, Name: "NVIDIA Example Card", MemoryShareBytes: 8 * gib}}
			}), reason: []string{"lists 2 GPUs", "largest memory share"}},
		{name: "a name that holds RTX inside a word", goarch: ArchAMD64, want: VerdictNotSpark,
			profile: linux(func(p *Profile) { p.GPU.Name = "NVIDIA Example RTXCard" }), reason: []string{"not an RTX GPU"}},
		{name: "a GPU that is not RTX", goarch: ArchAMD64, want: VerdictNotSpark,
			profile: linux(func(p *Profile) { p.GPU.Name = "NVIDIA Example Card" }), reason: []string{"not an RTX GPU", "NVIDIA Example Card"}},
		{name: "no GPU, the tool is missing", goarch: ArchAMD64, want: VerdictNotSpark,
			profile: linux(func(p *Profile) {
				p.GPU = nil
				p.GPUAbsent = &Absent{Code: AbsentToolMissing, Message: "Example: no NVIDIA tool."}
			}), reason: []string{"no NVIDIA RTX GPU", "Example: no NVIDIA tool."}},
		{name: "arm64 with an RTX GPU", goarch: ArchARM64, want: VerdictNotSpark,
			profile: linux(nil), reason: []string{"Linux on Arm64 without WSL2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judgeOn("linux", tt.goarch, tt.profile)
			if got.Kind != tt.want {
				t.Errorf("Kind = %q, want %q (%s)", got.Kind, tt.want, got.Reason)
			}
			for _, part := range tt.reason {
				if !strings.Contains(got.Reason, part) {
					t.Errorf("Reason = %q, want it to hold %q", got.Reason, part)
				}
			}
			if strings.Contains(got.Reason, "Windows") || strings.Contains(got.Reason, "laptop") {
				t.Errorf("Reason = %q, want no word about Windows or a laptop", got.Reason)
			}
			checkMessage(t, got.Reason)
		})
	}
}

// TestJudgeReadsTheArchitectureOfTheProfile checks the call that Read makes:
// judge takes the architecture from the profile. A judge that drops it gives
// VerdictNotSpark here.
func TestJudgeReadsTheArchitectureOfTheProfile(t *testing.T) {
	profile := Profile{
		Architecture:  ArchAMD64,
		WindowsAbsent: &Absent{Code: AbsentNotSupported, Message: "Example."},
		GPU:           &GPU{Index: 0, Name: "NVIDIA GeForce RTX 5080", DriverVersion: "590.10", MemoryShareBytes: 16 * gib},
	}
	if got := judge("linux", profile); got.Kind != VerdictRTXLinux {
		t.Errorf("Kind = %q, want %q (%s)", got.Kind, VerdictRTXLinux, got.Reason)
	}
}

// TestJudgeOnLinuxARM gives the verdict of Linux on Arm64. Only WSL2 with a GPU
// whose name says RTX Spark is an RTX Spark (D1573). Every other fact that
// Spork cannot read gives VerdictUnknown, and a list with no GPU gives no.
func TestJudgeOnLinuxARM(t *testing.T) {
	const spark = "NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)"
	armLinux := func(wsl2 bool, name string, change func(*Profile)) Profile {
		profile := Profile{
			Architecture:  ArchARM64,
			OS:            OSLinux,
			WindowsAbsent: &Absent{Code: AbsentNotSupported, Message: "Example."},
			Linux:         &Linux{Distribution: "Example", Version: "1", Kernel: "6.6.0", WSL2: wsl2},
			GPU:           &GPU{Index: 0, Name: name, DriverVersion: "621.12", MemoryShareBytes: 96 << 30},
		}
		if change != nil {
			change(&profile)
		}
		return profile
	}
	noGPU := func(code AbsentCode) func(*Profile) {
		return func(p *Profile) {
			p.GPU = nil
			p.GPUAbsent = &Absent{Code: code, Message: "Example: the tool did not give a GPU."}
		}
	}
	tests := []struct {
		name    string
		profile Profile
		want    VerdictKind
		reason  []string
	}{
		{name: "WSL2 with the RTX Spark name", want: VerdictSparkWSL2, reason: []string{"under WSL2", spark},
			profile: armLinux(true, spark, nil)},
		{name: "WSL2 with the short name", want: VerdictSparkWSL2, reason: []string{"RTX Spark N1X"},
			profile: armLinux(true, "RTX Spark N1X", nil)},
		{name: "WSL2 with the name in other letters", want: VerdictSparkWSL2,
			profile: armLinux(true, "nvidia rtx spark", nil)},
		{name: "WSL2 with two GPUs, the Spark one used", want: VerdictSparkWSL2, reason: []string{"lists 2 GPUs", "largest memory share"},
			profile: armLinux(true, spark, func(p *Profile) {
				p.OtherGPUs = []GPU{{Index: 1, Name: "NVIDIA GeForce RTX 5080", DriverVersion: "621.12", MemoryShareBytes: 16 << 30}}
			})},
		{name: "WSL2 with an RTX Spark only in the other GPUs", want: VerdictUnknown, reason: []string{"does not say RTX Spark"},
			profile: armLinux(true, "NVIDIA GeForce RTX 5080", func(p *Profile) {
				p.OtherGPUs = []GPU{{Index: 1, Name: spark, DriverVersion: "621.12", MemoryShareBytes: 8 << 30}}
			})},
		{name: "WSL2 with an RTX 5080", want: VerdictUnknown, reason: []string{"does not say RTX Spark"},
			profile: armLinux(true, "NVIDIA GeForce RTX 5080", nil)},
		{name: "WSL2 with another NVIDIA GPU", want: VerdictUnknown, reason: []string{"does not say RTX Spark"},
			profile: armLinux(true, "NVIDIA Example Card", nil)},
		{name: "WSL2 with a name that holds RTX Spark inside a word", want: VerdictUnknown, reason: []string{"does not say RTX Spark"},
			profile: armLinux(true, "RTX Sparkle", nil)},
		{name: "WSL2 with an empty name", want: VerdictUnknown, reason: []string{"does not say RTX Spark"},
			profile: armLinux(true, "", nil)},
		{name: "WSL2 and the tool timed out", want: VerdictUnknown, reason: []string{"could not find out which GPU"},
			profile: armLinux(true, "", noGPU(AbsentTimedOut))},
		{name: "WSL2 and the tool is missing", want: VerdictUnknown, reason: []string{"could not find out which GPU"},
			profile: armLinux(true, "", noGPU(AbsentToolMissing))},
		{name: "WSL2 and the list has no GPU", want: VerdictNotSpark, reason: []string{"under WSL2", "no NVIDIA GPU"},
			profile: armLinux(true, "", noGPU(AbsentNotFound))},
		{name: "no WSL2 with the RTX Spark name", want: VerdictUnknown, reason: []string{"without WSL2", "Nobody has tried"},
			profile: armLinux(false, spark, nil)},
		{name: "no WSL2 with another GPU", want: VerdictNotSpark, reason: []string{"without WSL2", "Nobody has tried"},
			profile: armLinux(false, "NVIDIA GeForce RTX 5080", nil)},
		{name: "no WSL2 and no GPU", want: VerdictNotSpark, reason: []string{"without WSL2"},
			profile: armLinux(false, "", noGPU(AbsentToolMissing))},
		{name: "no Linux part", want: VerdictUnknown, reason: []string{"without WSL2"},
			profile: func() Profile {
				p := armLinux(false, spark, nil)
				p.Linux = nil
				return p
			}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judge("linux", tt.profile)
			if got.Kind != tt.want {
				t.Errorf("Kind = %q, want %q (%s)", got.Kind, tt.want, got.Reason)
			}
			for _, part := range tt.reason {
				if !strings.Contains(got.Reason, part) {
					t.Errorf("Reason = %q, want it to hold %q", got.Reason, part)
				}
			}
			if strings.Contains(got.Reason, "Windows") || strings.Contains(got.Reason, "laptop") {
				t.Errorf("Reason = %q, want no word about Windows or a laptop", got.Reason)
			}
			checkMessage(t, got.Reason)
		})
	}
}

// TestReadUnderWSL2OnAnRTXSpark checks the whole path from the recorded files
// and the NVIDIA tool to the verdict, on an invented RTX Spark under WSL2.
// The memory kind is unified, as it is on Windows on Arm.
func TestReadUnderWSL2OnAnRTXSpark(t *testing.T) {
	files := exampleFiles()
	files.texts[FileKernelRelease] = "6.6.87.2-microsoft-standard-WSL2\n"
	tool := &fakeTool{output: "0, 98304, 621.12, NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)\n"}
	profile := mustRead(t, newLinuxReader(files, tool, ArchARM64))
	if profile.Verdict.Kind != VerdictSparkWSL2 {
		t.Fatalf("Kind = %q, want %q (%s)", profile.Verdict.Kind, VerdictSparkWSL2, profile.Verdict.Reason)
	}
	if profile.Linux == nil || !profile.Linux.WSL2 {
		t.Errorf("Linux = %+v, want the WSL2 mark", profile.Linux)
	}
	if profile.MemoryKind != MemoryUnified {
		t.Errorf("MemoryKind = %q, want %q", profile.MemoryKind, MemoryUnified)
	}
	if profile.GPU == nil || profile.GPU.MemoryShareBytes != 103079215104 {
		t.Errorf("GPU = %+v, want the share of 96 GiB", profile.GPU)
	}
	checkMessage(t, profile.Verdict.Reason)
}
