package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// healthyEnv is the environment of an x86-64 system with what Basalt needs.
func healthyEnv() fakeEnv {
	return healthyEnvFor(0x0303)
}

// healthyEnvFor is the environment of a system with what Basalt needs, with
// the libraries of the processor that the flags name: 0x0303 for x86-64 and
// 0x0a03 for Arm64. The library names are the ones the check looks for; the
// paths are invented.
func healthyEnvFor(flag uint32) fakeEnv {
	return fakeEnv{
		cache: loaderCache(
			loaderEntry{flag, cublasLibrary, "/example/cuda/lib/" + cublasLibrary},
			loaderEntry{flag, cublasLtLibrary, "/example/cuda/lib/" + cublasLtLibrary},
			loaderEntry{flag, glibcLibrary, "/example/lib/" + glibcLibrary},
			loaderEntry{flag, stdcxxLibrary, "/example/lib/" + stdcxxLibrary},
			loaderEntry{0x0003, "libexample-i386.so.1", "/example/lib32/libexample-i386.so.1"},
		),
		files: map[string]bool{
			"/example/cuda/lib/" + cublasLibrary:   true,
			"/example/cuda/lib/" + cublasLtLibrary: true,
			"/example/lib/" + glibcLibrary:         true,
			"/example/lib/" + stdcxxLibrary:        true,
		},
		versions: map[string][]string{
			"/example/lib/" + glibcLibrary:  {"GLIBC_2.2.5", "GLIBC_2.35", "GLIBC_2.38", "GLIBC_PRIVATE"},
			"/example/lib/" + stdcxxLibrary: {"GLIBCXX_3.4.29", "GLIBCXX_3.4.32", "CXXABI_1.3.13"},
		},
	}
}

// runBasalt runs the check of the needs with the environment and the profile.
func runBasalt(t *testing.T, env EnvFacts, p machine.Profile) Result {
	t.Helper()
	return basaltNeeds(fixedProfile(p), env, "").Run(context.Background())
}

// runBasaltWithFolder runs the check of the needs with engines.cublas_dir set.
// The folder is invented, and no text of the finding may show it.
func runBasaltWithFolder(t *testing.T, env EnvFacts, p machine.Profile) Result {
	t.Helper()
	return basaltNeeds(fixedProfile(p), env, "/example/cublas-folder").Run(context.Background())
}

// noCuBLASEnv is the environment of a system whose loader cache lists glibc
// and libstdc++ for the processor of flag, and no cuBLAS library.
func noCuBLASEnv(flag uint32) fakeEnv {
	env := healthyEnvFor(flag)
	env.cache = loaderCache(
		loaderEntry{flag, glibcLibrary, "/example/lib/" + glibcLibrary},
		loaderEntry{flag, stdcxxLibrary, "/example/lib/" + stdcxxLibrary},
	)
	return env
}

// withoutEntry returns the healthy environment without the cache entries of
// one library name.
func withoutEntry(name string) fakeEnv {
	env := healthyEnv()
	env.cache = loaderCache(healthyEntriesWithout(name)...)
	return env
}

// healthyEntriesWithout returns the cache entries of the healthy x86-64
// environment, without the ones of one name.
func healthyEntriesWithout(name string) []loaderEntry {
	return healthyEntriesWithoutFor(0x0303, name)
}

// healthyEntriesWithoutFor returns the cache entries of the healthy environment
// for the processor of flag, without the ones of one name.
func healthyEntriesWithoutFor(flag uint32, name string) []loaderEntry {
	all := []loaderEntry{
		{flag, cublasLibrary, "/example/cuda/lib/" + cublasLibrary},
		{flag, cublasLtLibrary, "/example/cuda/lib/" + cublasLtLibrary},
		{flag, glibcLibrary, "/example/lib/" + glibcLibrary},
		{flag, stdcxxLibrary, "/example/lib/" + stdcxxLibrary},
	}
	var out []loaderEntry
	for _, e := range all {
		if e.key != name {
			out = append(out, e)
		}
	}
	return out
}

// sparkBlackwellWSL2 returns the profile of an RTX Spark under WSL2, with the
// GPU name that the NVIDIA tool gives on that machine.
func sparkBlackwellWSL2() machine.Profile {
	p := sparkWSL2Profile()
	p.GPU.Name = "NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)"
	return p
}

// unknownKindProfile returns the profile of a system whose kind Spork cannot
// tell: a Linux part, and no GPU and no verdict of a kind that Basalt runs on.
func unknownKindProfile() machine.Profile {
	p := linuxProfile()
	p.Verdict = machine.Verdict{Kind: machine.VerdictUnknown, Reason: "Example reason."}
	return p
}

// gpuProfile returns the profile of the Linux system with one GPU of this name.
func gpuProfile(name string) machine.Profile {
	p := rtxLinuxProfile()
	p.GPU.Name = name
	return p
}

// evidenceOf returns the value of one evidence row, or the empty text.
func rowValue(r Result, label string) string {
	for _, e := range r.Evidence {
		if e.Label == label {
			return e.Value
		}
	}
	return ""
}

func TestBasaltNeeds(t *testing.T) {
	onWSL2 := func(p machine.Profile) machine.Profile {
		p.Linux.WSL2 = true
		return p
	}
	tests := []struct {
		name    string
		env     func() EnvFacts
		profile machine.Profile
		status  apitypes.DoctorStatus
		summary string
		// text is a sentence the explanation or summary must hold.
		text string
	}{
		{"all needs met", func() EnvFacts { return healthyEnv() }, rtxLinuxProfile(),
			apitypes.DoctorOK, "This system has what Basalt needs.", ""},
		{"all needs met under WSL2", func() EnvFacts { return healthyEnv() }, onWSL2(rtxLinuxProfile()),
			apitypes.DoctorInfo, "WSL2 limits the RAM that CUDA can pin.", "CUDA can fail to pin memory"},
		{"libcublas missing from the cache", func() EnvFacts { return withoutEntry(cublasLibrary) }, rtxLinuxProfile(),
			apitypes.DoctorFail, "lacks what Basalt needs: " + cublasLibrary + ".", "Install the cuBLAS package of CUDA 13"},
		{"libcublasLt listed, but its file is gone", func() EnvFacts {
			env := healthyEnv()
			delete(env.files, "/example/cuda/lib/"+cublasLtLibrary)
			return env
		}, rtxLinuxProfile(), apitypes.DoctorFail, cublasLtLibrary, "Install the cuBLAS package"},
		{"glibc without GLIBC_2.38", func() EnvFacts {
			env := healthyEnv()
			env.versions["/example/lib/"+glibcLibrary] = []string{"GLIBC_2.2.5", "GLIBC_2.35"}
			return env
		}, rtxLinuxProfile(), apitypes.DoctorFail, "glibc 2.38", "Use a newer release of your distribution"},
		{"libstdc++ without GLIBCXX_3.4.32", func() EnvFacts {
			env := healthyEnv()
			env.versions["/example/lib/"+stdcxxLibrary] = []string{"GLIBCXX_3.4.29"}
			return env
		}, rtxLinuxProfile(), apitypes.DoctorFail, "GLIBCXX_3.4.32 of libstdc++", "GCC 13.2"},
		{"an older GPU alone", func() EnvFacts { return healthyEnv() }, gpuProfile("NVIDIA GeForce RTX 4090"),
			apitypes.DoctorFail, "a Blackwell GPU", "NVIDIA tool names the GPU"},
		{"an older GPU beside a Blackwell GPU", func() EnvFacts { return healthyEnv() }, func() machine.Profile {
			p := rtxLinuxProfile()
			p.GPU.Name = "NVIDIA GeForce RTX 4090"
			p.OtherGPUs = []machine.GPU{{Name: "NVIDIA RTX PRO 6000 Blackwell Workstation Edition"}}
			return p
		}(), apitypes.DoctorOK, "This system has what Basalt needs.", ""},
		{"a GPU of unknown generation", func() EnvFacts { return healthyEnv() }, gpuProfile("NVIDIA RTX 6080"),
			apitypes.DoctorInfo, "Spork cannot tell whether the GPU is a Blackwell GPU.", "generation of the"},
		{"every need missing in one summary", func() EnvFacts { return fakeEnv{cache: loaderCache()} }, gpuProfile("NVIDIA GeForce RTX 4090"),
			apitypes.DoctorFail, "libcublas.so.13, libcublasLt.so.13, glibc 2.38, GLIBCXX_3.4.32 of libstdc++, a Blackwell GPU.", "Install the cuBLAS package"},
		{"the cache cannot be read beside an older GPU", func() EnvFacts {
			return fakeEnv{cacheErr: errors.New("example: the read failed")}
		}, gpuProfile("NVIDIA GeForce RTX 4090"), apitypes.DoctorFail, "a Blackwell GPU", ""},
		{"the cache cannot be read beside a Blackwell GPU", func() EnvFacts {
			return fakeEnv{cacheErr: errors.New("example: the read failed")}
		}, rtxLinuxProfile(), apitypes.DoctorWarn, "could not read everything that Basalt needs", "ldconfig"},
		{"the cache is missing", func() EnvFacts { return fakeEnv{} }, rtxLinuxProfile(),
			apitypes.DoctorWarn, "could not read everything that Basalt needs", ""},
		{"a library cannot be read", func() EnvFacts {
			env := healthyEnv()
			env.versions = nil
			env.versionsErr = errors.New("example: the library cannot be read")
			return env
		}, rtxLinuxProfile(), apitypes.DoctorWarn, "could not read everything that Basalt needs", ""},
		{"WSL2 with a missing library", func() EnvFacts { return withoutEntry(glibcLibrary) }, onWSL2(rtxLinuxProfile()),
			apitypes.DoctorFail, "glibc 2.38", "CUDA can fail to pin memory"},
		{"an RTX Spark under WSL2 with the Arm64 libraries", func() EnvFacts { return healthyEnvFor(0x0a03) }, sparkBlackwellWSL2(),
			apitypes.DoctorInfo, "WSL2 limits the RAM that CUDA can pin.", "CUDA can fail to pin memory"},
		{"an RTX Spark under WSL2 with only x86-64 libraries", func() EnvFacts { return healthyEnv() }, sparkBlackwellWSL2(),
			apitypes.DoctorFail, "libcublas.so.13, libcublasLt.so.13, glibc 2.38, GLIBCXX_3.4.32 of libstdc++.", "Install the cuBLAS package"},
		{"an RTX Spark under WSL2 with a missing cuBLAS library", func() EnvFacts {
			env := healthyEnvFor(0x0a03)
			env.cache = loaderCache(healthyEntriesWithoutFor(0x0a03, cublasLtLibrary)...)
			return env
		}, sparkBlackwellWSL2(), apitypes.DoctorFail, cublasLtLibrary + ".", "Install the cuBLAS package"},
		{"an RTX Spark under WSL2 with a GPU of unknown generation", func() EnvFacts { return healthyEnvFor(0x0a03) }, func() machine.Profile {
			p := sparkWSL2Profile()
			p.GPU.Name = "NVIDIA RTX 6080"
			return p
		}(), apitypes.DoctorInfo, "Spork cannot tell whether the GPU is a Blackwell GPU.", "generation of the"},
		{"a machine of unknown kind", func() EnvFacts { return healthyEnv() }, unknownKindProfile(),
			apitypes.DoctorInfo, "Spork cannot tell what kind of machine this is, so it skips this check.", seeIdentity},
		{"not an RTX Linux machine", func() EnvFacts { return healthyEnv() }, linuxProfile(),
			apitypes.DoctorInfo, "this machine is neither", seeIdentity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runBasalt(t, tt.env(), tt.profile)
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (summary %q)", r.Status, tt.status, r.Summary)
			}
			if !strings.Contains(r.Summary, tt.summary) {
				t.Errorf("summary = %q, want it to hold %q", r.Summary, tt.summary)
			}
			if tt.text != "" && !strings.Contains(resultText(r), tt.text) {
				t.Errorf("the text of the finding does not hold %q: %q", tt.text, resultText(r))
			}
		})
	}
}

// TestBasaltNeedsGivesEachEvidenceRow checks the rows and their values: one row
// for each need, the GPU, and the WSL2 state.
func TestBasaltNeedsGivesEachEvidenceRow(t *testing.T) {
	r := runBasalt(t, healthyEnv(), rtxLinuxProfile())
	var labels []string
	for _, e := range r.Evidence {
		labels = append(labels, e.Label)
	}
	want := []string{cublasLibrary, cublasLtLibrary, "glibc", "libstdc++", "GPU", "WSL2"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Errorf("evidence labels = %v, want %v", labels, want)
	}
	if got := rowValue(r, "GPU"); got != "NVIDIA GeForce RTX 5080, Blackwell" {
		t.Errorf("GPU row = %q", got)
	}
	if got := rowValue(r, "glibc"); got != "GLIBC_2.38, GLIBC_2.38 needed" {
		t.Errorf("glibc row = %q", got)
	}
	if r.FieldNote != "FN-49" {
		t.Errorf("field note = %q, want FN-49", r.FieldNote)
	}
}

// TestBasaltNeedsGivesEachFixOnce checks that the fix of a need that is missing
// twice, such as the two cuBLAS libraries, is in the finding once.
func TestBasaltNeedsGivesEachFixOnce(t *testing.T) {
	r := runBasalt(t, fakeEnv{cache: loaderCache()}, rtxLinuxProfile())
	if n := strings.Count(r.Explanation, "Install the cuBLAS package"); n != 1 {
		t.Errorf("the cuBLAS fix is in the finding %d times, want once", n)
	}
	if !strings.Contains(r.Explanation, linuxInstallGuide) {
		t.Errorf("the explanation does not link the install guide: %q", r.Explanation)
	}
}

// TestBasaltNeedsShowsNoPath checks that no text of the finding holds the path
// of a library, even when a read error holds it.
func TestBasaltNeedsShowsNoPath(t *testing.T) {
	const home = "/example/home/spork-user"
	env := fakeEnv{
		cache: loaderCache(
			loaderEntry{0x0303, cublasLibrary, home + "/lib/" + cublasLibrary},
			loaderEntry{0x0303, cublasLtLibrary, home + "/lib/" + cublasLtLibrary},
			loaderEntry{0x0303, glibcLibrary, home + "/lib/" + glibcLibrary},
			loaderEntry{0x0303, stdcxxLibrary, home + "/lib/" + stdcxxLibrary},
		),
		files: map[string]bool{
			home + "/lib/" + cublasLibrary:   true,
			home + "/lib/" + cublasLtLibrary: true,
			home + "/lib/" + glibcLibrary:    true,
			home + "/lib/" + stdcxxLibrary:   true,
		},
		versionsErr: errors.New("open " + home + "/lib/" + glibcLibrary + ": permission denied"),
	}
	r := runBasalt(t, env, rtxLinuxProfile())
	if strings.Contains(resultText(r), "spork-user") || strings.Contains(resultText(r), "/example/home") {
		t.Errorf("the finding shows a path: %q", resultText(r))
	}
}

// TestGenerationOf checks the generation that each GPU name says.
func TestGenerationOf(t *testing.T) {
	tests := []struct {
		name string
		want gpuGeneration
	}{
		{"NVIDIA GeForce RTX 5090", generationBlackwell},
		{"NVIDIA GeForce RTX 5070 Ti", generationBlackwell},
		{"NVIDIA GeForce RTX 5080 Laptop GPU", generationBlackwell},
		{"NVIDIA RTX PRO 6000 Blackwell Workstation Edition", generationBlackwell},
		{"NVIDIA RTX Spark N1X", generationBlackwell},
		{"NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)", generationBlackwell},
		{"NVIDIA GeForce RTX 4090", generationOlder},
		{"NVIDIA GeForce RTX 3060", generationOlder},
		{"NVIDIA RTX 6000 Ada Generation", generationOlder},
		{"NVIDIA RTX A2000", generationOlder},
		{"NVIDIA RTX 6000", generationUnknown},
		{"NVIDIA RTX 6080", generationUnknown},
		{"", generationUnknown},
	}
	for _, tt := range tests {
		if got := generationOf(tt.name); got != tt.want {
			t.Errorf("generationOf(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestNewestVersion checks that the versions are compared by their numbers.
func TestNewestVersion(t *testing.T) {
	names := []string{"GLIBC_2.2.5", "GLIBC_2.4", "GLIBC_2.38", "GLIBC_PRIVATE", "CXXABI_1.3.13"}
	if got := newestVersion(names, "GLIBC_"); got != "GLIBC_2.38" {
		t.Errorf("newest GLIBC_ = %q, want GLIBC_2.38", got)
	}
	if got := newestVersion(names, "GLIBCXX_"); got != "" {
		t.Errorf("newest GLIBCXX_ = %q, want none", got)
	}
}

// TestBasaltNeedsWithoutCacheIsNotOK checks that a missing loader cache gives
// a warning with its reason, and never ok.
func TestBasaltNeedsWithoutCacheIsNotOK(t *testing.T) {
	r := runBasalt(t, fakeEnv{}, rtxLinuxProfile())
	if r.Status != apitypes.DoctorWarn {
		t.Errorf("status = %s, want warn without the loader cache", r.Status)
	}
	if !strings.Contains(r.Explanation, "ldconfig") {
		t.Errorf("the explanation does not say how Spork reads the needs: %q", r.Explanation)
	}
}

// TestBasaltArch checks the processor whose Basalt archive each system takes.
// A system without a rule gets no processor.
func TestBasaltArch(t *testing.T) {
	noGPU := rtxLinuxProfile()
	noGPU.GPU = nil
	tests := []struct {
		name    string
		profile machine.Profile
		arch    string
		ok      bool
	}{
		{"Linux x86-64 with an RTX GPU", rtxLinuxProfile(), machine.ArchAMD64, true},
		{"an RTX Spark under WSL2", sparkBlackwellWSL2(), machine.ArchARM64, true},
		{"an RTX Spark under WSL2 without a GPU", func() machine.Profile {
			p := sparkBlackwellWSL2()
			p.GPU = nil
			return p
		}(), "", false},
		{"Linux x86-64 without a GPU", noGPU, "", false},
		{"a machine of unknown kind", unknownKindProfile(), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arch, ok := basaltArch(tt.profile)
			if arch != tt.arch || ok != tt.ok {
				t.Errorf("basaltArch = %q, %t, want %q, %t", arch, ok, tt.arch, tt.ok)
			}
		})
	}
}

// TestBasaltNeedsReadsTheArchitectureOfTheSystem checks that an RTX Spark under
// WSL2 gets the libraries of Arm64, and that an x86-64 library in the cache
// does not count there. The x86-64 cache is healthy, so only the architecture
// decides the result.
func TestBasaltNeedsReadsTheArchitectureOfTheSystem(t *testing.T) {
	r := runBasalt(t, healthyEnv(), sparkBlackwellWSL2())
	if r.Status != apitypes.DoctorFail || !strings.Contains(r.Summary, "libcublas.so.13, libcublasLt.so.13, glibc 2.38, GLIBCXX_3.4.32 of libstdc++") {
		t.Errorf("result = %s %q, want fail with all four Arm64 needs missing", r.Status, r.Summary)
	}
	if got := rowValue(r, cublasLibrary); got != "missing" {
		t.Errorf("%s row = %q, want missing", cublasLibrary, got)
	}
	if got := rowValue(r, "GPU"); got != "NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU), Blackwell" {
		t.Errorf("GPU row = %q", got)
	}
}

// TestBasaltNeedsSaysWhatItReads checks that a missing library names the
// setting engines.cublas_dir, and says that the check does not read its folder.
func TestBasaltNeedsSaysWhatItReads(t *testing.T) {
	r := runBasalt(t, fakeEnv{cache: loaderCache()}, rtxLinuxProfile())
	for _, want := range []string{"engines.cublas_dir", "reads only the loader cache"} {
		if !strings.Contains(r.Explanation, want) {
			t.Errorf("the explanation does not hold %q: %q", want, r.Explanation)
		}
	}
	if strings.Contains(r.Explanation, "does not pass LD_LIBRARY_PATH") {
		t.Errorf("the explanation still says that Spork does not pass LD_LIBRARY_PATH: %q", r.Explanation)
	}
}

// TestBasaltNeedsWithFolderSetting checks the cuBLAS libraries when
// engines.cublas_dir is set. A library that the cache lacks is information,
// because this check does not read the folder. The other needs still decide.
func TestBasaltNeedsWithFolderSetting(t *testing.T) {
	oldGlibc := func(flag uint32) fakeEnv {
		env := noCuBLASEnv(flag)
		env.versions["/example/lib/"+glibcLibrary] = []string{"GLIBC_2.2.5", "GLIBC_2.35"}
		return env
	}
	tests := []struct {
		name    string
		env     func() EnvFacts
		profile machine.Profile
		status  apitypes.DoctorStatus
		summary string
		text    string
	}{
		{"an RTX Spark under WSL2 without cuBLAS in the cache", func() EnvFacts { return noCuBLASEnv(0x0a03) }, sparkBlackwellWSL2(),
			apitypes.DoctorInfo, folderSummary, "engines.cublas_dir names a folder"},
		{"Linux x86-64 without cuBLAS in the cache", func() EnvFacts { return noCuBLASEnv(0x0303) }, rtxLinuxProfile(),
			apitypes.DoctorInfo, folderSummary, "engines.cublas_dir names a folder"},
		{"an RTX Spark under WSL2 with an old glibc", func() EnvFacts { return oldGlibc(0x0a03) }, sparkBlackwellWSL2(),
			apitypes.DoctorFail, "lacks what Basalt needs: glibc 2.38.", "Use a newer release"},
		{"Linux x86-64 with an old glibc", func() EnvFacts { return oldGlibc(0x0303) }, rtxLinuxProfile(),
			apitypes.DoctorFail, "lacks what Basalt needs: glibc 2.38.", "Use a newer release"},
		{"Linux x86-64 with everything present", func() EnvFacts { return healthyEnv() }, rtxLinuxProfile(),
			apitypes.DoctorOK, "This system has what Basalt needs.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runBasaltWithFolder(t, tt.env(), tt.profile)
			if r.Status != tt.status {
				t.Errorf("status = %s, want %s (summary %q)", r.Status, tt.status, r.Summary)
			}
			if !strings.Contains(r.Summary, tt.summary) {
				t.Errorf("summary = %q, want it to hold %q", r.Summary, tt.summary)
			}
			if tt.text != "" && !strings.Contains(resultText(r), tt.text) {
				t.Errorf("the text of the finding does not hold %q: %q", tt.text, resultText(r))
			}
			if strings.Contains(resultText(r), "cublas-folder") {
				t.Errorf("the finding shows the folder of the setting: %q", resultText(r))
			}
		})
	}
}

// TestBasaltNeedsWithoutFolderSettingFailsForCuBLAS checks that an empty setting
// keeps the failure for a missing cuBLAS library, on Arm64 too, and that the
// fix names the setting with a folder and the restart.
func TestBasaltNeedsWithoutFolderSettingFailsForCuBLAS(t *testing.T) {
	r := runBasalt(t, noCuBLASEnv(0x0a03), sparkBlackwellWSL2())
	if r.Status != apitypes.DoctorFail || !strings.Contains(r.Summary, cublasLibrary) {
		t.Errorf("result = %s %q, want fail for the cuBLAS libraries", r.Status, r.Summary)
	}
	for _, want := range []string{"engines.cublas_dir <folder>", "then restart Spork"} {
		if !strings.Contains(r.Explanation, want) {
			t.Errorf("the explanation does not hold %q: %q", want, r.Explanation)
		}
	}
}
