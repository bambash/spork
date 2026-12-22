package machine

import "testing"

// TestMemoryKindOf checks each row of the rule of memoryKindOf, in the order
// of the rows. The verdict is not an input: the profiles here set no verdict,
// and TestMemoryKindDoesNotDependOnTheVerdict sets one.
func TestMemoryKindOf(t *testing.T) {
	gpu := func() *GPU {
		return ptr(GPU{Index: 0, Name: "Example GPU", DriverVersion: "550.10", MemoryShareBytes: 16 * gib})
	}
	wslLinux := &Linux{Distribution: "Example Linux", WSL2: true}
	plainLinux := &Linux{Distribution: "Example Linux"}

	tests := []struct {
		name    string
		profile Profile
		want    MemoryKind
	}{
		{"row 1: no GPU", Profile{OS: OSWindows, Architecture: ArchARM64}, MemoryKindUnknown},
		{"row 1: no GPU on x86-64", Profile{OS: OSLinux, Architecture: ArchAMD64}, MemoryKindUnknown},
		{"row 2: x86-64 on Windows", Profile{OS: OSWindows, Architecture: ArchAMD64, GPU: gpu()}, MemoryDiscrete},
		{"row 2: x86-64 on Linux", Profile{OS: OSLinux, Architecture: ArchAMD64, GPU: gpu(), Linux: plainLinux}, MemoryDiscrete},
		{"row 2 needs a known system", Profile{OS: "darwin", Architecture: ArchAMD64, GPU: gpu()}, MemoryKindUnknown},
		{"row 3: Arm64 with another GPU", Profile{OS: OSWindows, Architecture: ArchARM64, GPU: gpu(), OtherGPUs: []GPU{*gpu()}}, MemoryKindUnknown},
		{"row 4: Arm64 on Windows", Profile{OS: OSWindows, Architecture: ArchARM64, GPU: gpu()}, MemoryUnified},
		{"row 5: Arm64 on Linux under WSL2", Profile{OS: OSLinux, Architecture: ArchARM64, GPU: gpu(), Linux: wslLinux}, MemoryUnified},
		{"row 6: Arm64 on Linux, not WSL2", Profile{OS: OSLinux, Architecture: ArchARM64, GPU: gpu(), Linux: plainLinux}, MemoryKindUnknown},
		{"row 6: Arm64 on Linux with no Linux part", Profile{OS: OSLinux, Architecture: ArchARM64, GPU: gpu()}, MemoryKindUnknown},
		{"row 6: no system", Profile{Architecture: ArchARM64, GPU: gpu()}, MemoryKindUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := memoryKindOf(tt.profile); got != tt.want {
				t.Errorf("memoryKindOf = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestMemoryKindDoesNotDependOnTheVerdict changes only the verdict and the
// device name of a profile, and checks that the kind stays the same.
func TestMemoryKindDoesNotDependOnTheVerdict(t *testing.T) {
	base := Profile{
		OS:           OSWindows,
		Architecture: ArchARM64,
		GPU:          ptr(GPU{Index: 0, Name: "Example GPU", DriverVersion: "550.10", MemoryShareBytes: 16 * gib}),
	}
	verdicts := []Verdict{
		{Kind: VerdictSpark, Reason: "Example"},
		{Kind: VerdictSparkUntested, Reason: "Example"},
		{Kind: VerdictNotSpark, Reason: "Example"},
		{Kind: VerdictUnknown, Reason: "Example"},
	}
	want := memoryKindOf(base)
	for _, verdict := range verdicts {
		profile := base
		profile.Verdict = verdict
		profile.Device = &Device{Maker: "Example Maker", Model: "Example Model"}
		if got := memoryKindOf(profile); got != want {
			t.Errorf("with the verdict %q the kind is %q, want %q", verdict.Kind, got, want)
		}
	}
}
