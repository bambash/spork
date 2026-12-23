package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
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

// Invented folders of the tests. No text of a finding may hold one of them.
const (
	settingFolder = "/example/cublas-folder"
	copyRoot      = "/example/copy-root"
	copyFolder    = copyRoot + "/spork-cublas"
)

// fakeFolders gives the folder that a start sets for the loader. The setting
// gives settingFolder when hasSetting is set, and the copy at copyRoot gives
// copyFolder when hasCopy is set. The errors are the refusals of the folders.
type fakeFolders struct {
	hasSetting bool
	hasCopy    bool
	settingErr error
	copyErr    error
}

// folder is the Folder function of the check.
func (f fakeFolders) folder(root, setting string) (string, error) {
	if setting != "" {
		if f.settingErr != nil {
			return "", f.settingErr
		}
		if f.hasSetting {
			return settingFolder, nil
		}
		return "", nil
	}
	if root == copyRoot {
		if f.copyErr != nil {
			return "", f.copyErr
		}
		if f.hasCopy {
			return copyFolder, nil
		}
	}
	return "", nil
}

// copiesRead gives the copies of Basalt that the record holds.
func copiesRead(recs ...enginemgr.Record) func(context.Context) ([]enginemgr.Record, string, error) {
	return func(context.Context) ([]enginemgr.Record, string, error) { return recs, "", nil }
}

// copiesUnread gives an error: the record of the copies cannot be read.
func copiesUnread(context.Context) ([]enginemgr.Record, string, error) {
	return nil, "", errors.New("example: the record cannot be read")
}

// copyRecord is a copy of Basalt at copyRoot that can run and was installed
// with the libraries of an invented package.
func copyRecord() enginemgr.Record {
	return enginemgr.Record{ID: "copy-1", Engine: engine.Basalt, Root: copyRoot, Health: engine.HealthOK,
		Managed: &enginemgr.Managed{LibrariesPackage: "libcublas 13.11.0.59"}}
}

// runBasalt runs the check of the needs with the environment and the profile,
// for a system with no setting, no copy of Basalt, and no folder of its own.
func runBasalt(t *testing.T, env EnvFacts, p machine.Profile) Result {
	t.Helper()
	cb := cublasRead{Copies: copiesRead(), Folder: fakeFolders{}.folder}
	return basaltNeeds(fixedProfile(p), env, cb).Run(context.Background())
}

// runBasaltWith runs the check of the needs with the setting, the records and
// the folders that the fake gives.
func runBasaltWith(t *testing.T, env EnvFacts, p machine.Profile, setting string,
	copies func(context.Context) ([]enginemgr.Record, string, error), f fakeFolders) Result {
	t.Helper()
	cb := cublasRead{Setting: setting, Copies: copies, Folder: f.folder}
	return basaltNeeds(fixedProfile(p), env, cb).Run(context.Background())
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

// rowValue returns the value of one evidence row, or the empty text.
func rowValue(r Result, label string) string {
	for _, e := range r.Evidence {
		if e.Label == label {
			return e.Value
		}
	}
	return ""
}

// onWSL2 returns the profile with the WSL2 flag set.
func onWSL2(p machine.Profile) machine.Profile {
	p.Linux.WSL2 = true
	return p
}

func TestBasaltNeeds(t *testing.T) {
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
		{"libcublas missing from the cache, and no copy of Basalt", func() EnvFacts { return withoutEntry(cublasLibrary) }, rtxLinuxProfile(),
			apitypes.DoctorInfo, "This system lacks " + cublasLibrary + " for now.", "The install of Basalt downloads it"},
		{"libcublasLt listed, but its file is gone, and no copy of Basalt", func() EnvFacts {
			env := healthyEnv()
			delete(env.files, "/example/cuda/lib/"+cublasLtLibrary)
			return env
		}, rtxLinuxProfile(), apitypes.DoctorInfo, "lacks " + cublasLtLibrary + " for now", ""},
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
			apitypes.DoctorFail, "lacks what Basalt needs: glibc 2.38, GLIBCXX_3.4.32 of libstdc++, a Blackwell GPU.", "Use a newer release"},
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
			apitypes.DoctorFail, "lacks what Basalt needs: glibc 2.38, GLIBCXX_3.4.32 of libstdc++.", "Use a newer release"},
		{"an RTX Spark under WSL2 with a missing cuBLAS library, and no copy", func() EnvFacts {
			env := healthyEnvFor(0x0a03)
			env.cache = loaderCache(healthyEntriesWithoutFor(0x0a03, cublasLtLibrary)...)
			return env
		}, sparkBlackwellWSL2(), apitypes.DoctorInfo, "lacks " + cublasLtLibrary + " for now", ""},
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

// TestBasaltNeedsGivesEachEvidenceRow checks the rows and their values: the
// source of the cuBLAS libraries, one row for each need, the GPU, and the WSL2
// state.
func TestBasaltNeedsGivesEachEvidenceRow(t *testing.T) {
	r := runBasalt(t, healthyEnv(), rtxLinuxProfile())
	var labels []string
	for _, e := range r.Evidence {
		labels = append(labels, e.Label)
	}
	want := []string{cublasSourceLabel, cublasLibrary, cublasLtLibrary, "glibc", "libstdc++", "GPU", "WSL2"}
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
	cb := cublasRead{Copies: copiesRead(copyRecord()), Folder: fakeFolders{}.folder}
	r := basaltNeeds(fixedProfile(rtxLinuxProfile()), fakeEnv{cache: loaderCache()}, cb).Run(context.Background())
	if n := strings.Count(r.Explanation, "Remove this copy of Basalt"); n != 1 {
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
	if r.Status != apitypes.DoctorFail || !strings.Contains(r.Summary, "lacks what Basalt needs: glibc 2.38, GLIBCXX_3.4.32 of libstdc++.") {
		t.Errorf("result = %s %q, want fail with the two Arm64 needs missing", r.Status, r.Summary)
	}
	if got := rowValue(r, cublasLibrary); got != "missing" {
		t.Errorf("%s row = %q, want missing", cublasLibrary, got)
	}
	if got := rowValue(r, "GPU"); got != "NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU), Blackwell" {
		t.Errorf("GPU row = %q", got)
	}
}

// TestBasaltNeedsSaysWhatItReads checks that a copy without the libraries gets
// the fix that names the setting, and that no text says that Spork does not
// pass LD_LIBRARY_PATH.
func TestBasaltNeedsSaysWhatItReads(t *testing.T) {
	r := runBasaltWith(t, fakeEnv{cache: loaderCache()}, rtxLinuxProfile(), "",
		copiesRead(copyRecord()), fakeFolders{})
	for _, want := range []string{"engines.cublas_dir", "sudo ldconfig"} {
		if !strings.Contains(r.Explanation, want) {
			t.Errorf("the explanation does not hold %q: %q", want, r.Explanation)
		}
	}
	if strings.Contains(resultText(r), "does not pass LD_LIBRARY_PATH") {
		t.Errorf("the finding still says that Spork does not pass LD_LIBRARY_PATH: %q", resultText(r))
	}
}

// TestBasaltNeedsCuBLASSources checks each source of the cuBLAS libraries on
// both processors: the row that names it, the status, and the finding.
func TestBasaltNeedsCuBLASSources(t *testing.T) {
	tests := []struct {
		name    string
		env     func(flag uint32) fakeEnv
		setting string
		copies  func(context.Context) ([]enginemgr.Record, string, error)
		f       fakeFolders
		status  apitypes.DoctorStatus
		row     string
		summary string
	}{
		{"the setting passes", noCuBLASEnv, settingFolder, copiesRead(copyRecord()),
			fakeFolders{hasSetting: true}, apitypes.DoctorOK, "the folder of engines.cublas_dir, version not known", "This system has what Basalt needs."},
		{"a copy passes, and the cache has nothing", noCuBLASEnv, "", copiesRead(copyRecord()),
			fakeFolders{hasCopy: true}, apitypes.DoctorOK, "the install of Basalt, libcublas 13.11.0.59", "This system has what Basalt needs."},
		{"the system has both libraries, and its link names the version", func(flag uint32) fakeEnv {
			env := healthyEnvFor(flag)
			env.links = map[string]string{"/example/cuda/lib/" + cublasLibrary: "libcublas.so.13.11.0.59"}
			return env
		}, "", copiesRead(), fakeFolders{}, apitypes.DoctorOK, "the system, 13.11.0.59", "This system has what Basalt needs."},
		{"the system has both libraries, and no version is named", healthyEnvFor,
			"", copiesRead(), fakeFolders{}, apitypes.DoctorOK, "the system, version not known", "This system has what Basalt needs."},
		{"a copy has no folder, and the cache has nothing", noCuBLASEnv, "", copiesRead(copyRecord()),
			fakeFolders{}, apitypes.DoctorFail, "none", "lacks what Basalt needs: " + cublasLibrary + ", " + cublasLtLibrary + "."},
		{"no copy of Basalt, and the cache has nothing", noCuBLASEnv, "", copiesRead(),
			fakeFolders{}, apitypes.DoctorInfo, "none yet", "This system has no cuBLAS libraries yet."},
		{"the setting is refused", noCuBLASEnv, settingFolder, copiesRead(copyRecord()),
			fakeFolders{settingErr: errors.New("another account can change the folder of engines.cublas_dir")},
			apitypes.DoctorFail, "refused", "The folder of engines.cublas_dir cannot be used for Basalt."},
		{"the copy is refused", noCuBLASEnv, "", copiesRead(copyRecord()),
			fakeFolders{copyErr: errors.New("the folder spork-cublas of this copy has no file")},
			apitypes.DoctorFail, "refused", "The cuBLAS folder of this copy of Basalt cannot be used."},
		{"the setting, the copy and the cache are all present: the setting wins", healthyEnvFor, settingFolder,
			copiesRead(copyRecord()), fakeFolders{hasSetting: true, hasCopy: true}, apitypes.DoctorOK,
			"the folder of engines.cublas_dir, version not known", "This system has what Basalt needs."},
		{"the copy and the cache are present: the copy wins", healthyEnvFor, "",
			copiesRead(copyRecord()), fakeFolders{hasCopy: true}, apitypes.DoctorOK,
			"the install of Basalt, libcublas 13.11.0.59", "This system has what Basalt needs."},
	}
	for _, proc := range []struct {
		name    string
		flag    uint32
		profile machine.Profile
	}{
		{"x86-64", 0x0303, rtxLinuxProfile()},
		{"an RTX Spark under WSL2", 0x0a03, sparkBlackwellWSL2()},
	} {
		for _, tt := range tests {
			t.Run(proc.name+" "+tt.name, func(t *testing.T) {
				r := runBasaltWith(t, tt.env(proc.flag), proc.profile, tt.setting, tt.copies, tt.f)
				if got := rowValue(r, cublasSourceLabel); got != tt.row {
					t.Errorf("source row = %q, want %q", got, tt.row)
				}
				want := tt.status
				if proc.flag == 0x0a03 && want == apitypes.DoctorOK {
					// WSL2 adds an information finding to a healthy system.
					want = apitypes.DoctorInfo
				}
				if r.Status != want {
					t.Errorf("status = %s, want %s (summary %q)", r.Status, want, r.Summary)
				}
				if !strings.Contains(resultText(r), tt.summary) {
					t.Errorf("the finding does not hold %q: %q", tt.summary, resultText(r))
				}
				if strings.Contains(resultText(r), "/example") {
					t.Errorf("the finding shows a folder: %q", resultText(r))
				}
			})
		}
	}
}

// TestBasaltNeedsSettingRefusedIsAFailure checks that a setting whose folder is
// refused fails even when the system has the libraries, and that the fix names
// the setting and the restart.
func TestBasaltNeedsSettingRefusedIsAFailure(t *testing.T) {
	r := runBasaltWith(t, healthyEnv(), rtxLinuxProfile(), settingFolder, copiesRead(),
		fakeFolders{settingErr: errors.New("the folder of engines.cublas_dir has no file libcublas.so.13")})
	if r.Status != apitypes.DoctorFail {
		t.Errorf("status = %s, want fail for a refused setting", r.Status)
	}
	for _, want := range []string{"engines.cublas_dir", "then restart Spork"} {
		if !strings.Contains(r.Explanation, want) {
			t.Errorf("the explanation does not hold %q: %q", want, r.Explanation)
		}
	}
}

// TestBasaltNeedsNoneYetIsNotAFailure checks that a system with no cuBLAS
// library and no copy of Basalt gets information, not a failure.
func TestBasaltNeedsNoneYetIsNotAFailure(t *testing.T) {
	r := runBasalt(t, noCuBLASEnv(0x0303), rtxLinuxProfile())
	if r.Status != apitypes.DoctorInfo {
		t.Errorf("status = %s, want info (summary %q)", r.Status, r.Summary)
	}
	if got := rowValue(r, cublasSourceLabel); got != "none yet" {
		t.Errorf("source row = %q, want none yet", got)
	}
}

// TestBasaltNeedsWithoutEngineRecordsWarns checks the command line, which may
// read no engine record: a copy that the check cannot read is a warning, and a
// system with the libraries in its cache is still ok.
func TestBasaltNeedsWithoutEngineRecordsWarns(t *testing.T) {
	cb := cublasRead{Copies: copiesUnread, Folder: fakeFolders{}.folder}
	r := basaltNeeds(fixedProfile(rtxLinuxProfile()), noCuBLASEnv(0x0303), cb).Run(context.Background())
	if r.Status != apitypes.DoctorWarn {
		t.Errorf("status = %s, want warn when no copy can be read (summary %q)", r.Status, r.Summary)
	}
	if got := rowValue(r, cublasSourceLabel); got != "not read" {
		t.Errorf("source row = %q, want not read", got)
	}
	r = basaltNeeds(fixedProfile(rtxLinuxProfile()), healthyEnv(), cb).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("status = %s, want ok when the system has the libraries (summary %q)", r.Status, r.Summary)
	}
}

// TestBasaltNeedsCopyFolderWithoutLibrariesMeansTheSystem checks that a copy
// whose folder holds no libraries is not a source, so the system's libraries
// are the source then.
func TestBasaltNeedsCopyFolderWithoutLibrariesMeansTheSystem(t *testing.T) {
	r := runBasaltWith(t, healthyEnv(), rtxLinuxProfile(), "", copiesRead(copyRecord()), fakeFolders{})
	if got := rowValue(r, cublasSourceLabel); got != "the system, version not known" {
		t.Errorf("source row = %q, want the system", got)
	}
}

// TestStartCopyOrder checks which copy of Basalt a start uses: the saved
// default when it can run, else the first copy that can run, else the first.
func TestStartCopyOrder(t *testing.T) {
	ok := func(id string) enginemgr.Record {
		return enginemgr.Record{ID: id, Health: engine.HealthOK}
	}
	broken := func(id string) enginemgr.Record {
		return enginemgr.Record{ID: id, Health: engine.HealthBroken}
	}
	tests := []struct {
		name  string
		recs  []enginemgr.Record
		saved string
		want  string
	}{
		{"the saved default can run", []enginemgr.Record{ok("a"), ok("b")}, "b", "b"},
		{"the saved default cannot run", []enginemgr.Record{broken("b"), ok("a")}, "b", "a"},
		{"no copy can run", []enginemgr.Record{broken("a"), broken("b")}, "", "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := startCopy(tt.recs, tt.saved)
			if !found || got.ID != tt.want {
				t.Errorf("startCopy = %q, %t, want %q", got.ID, found, tt.want)
			}
		})
	}
	if _, found := startCopy(nil, ""); found {
		t.Errorf("startCopy of no copy reports a copy")
	}
}

// TestBasaltFolderAgreesWithAStart checks the folder rules of a copy and of a
// setting with real folders, through the same function that the check uses. It
// runs on Linux only, where the rules of the loader apply.
func TestBasaltFolderAgreesWithAStart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the folder rules of the loader apply to Linux")
	}
	root := t.TempDir()
	folder := filepath.Join(root, "spork-cublas")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{cublasLibrary, cublasLtLibrary, "LICENSE-cublas.txt"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("example"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := basaltFolder(root, "")
	if err != nil {
		t.Fatalf("basaltFolder of a copy: %v", err)
	}
	if got == "" {
		t.Fatalf("basaltFolder gave no folder for a copy that holds both libraries")
	}
	if _, err := basaltFolder(root, filepath.Join(root, "missing")); err == nil {
		t.Errorf("basaltFolder accepted a setting whose folder does not exist")
	}
}

// TestBasaltNeedsSettingFolderOnDisk checks that a setting whose folder lacks a
// library is refused by the same check as a start, and that the finding does
// not show the folder. It runs on Linux only.
func TestBasaltNeedsSettingFolderOnDisk(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the folder rules of the loader apply to Linux")
	}
	folder := t.TempDir()
	cb := cublasRead{Setting: folder, Copies: copiesRead(), Folder: basaltFolder}
	r := basaltNeeds(fixedProfile(rtxLinuxProfile()), healthyEnv(), cb).Run(context.Background())
	if r.Status != apitypes.DoctorFail {
		t.Errorf("status = %s, want fail for a folder without the libraries", r.Status)
	}
	if strings.Contains(resultText(r), folder) {
		t.Errorf("the finding shows the folder of the setting")
	}
}

// TestBasaltNeedsKeepsThePresentLibrary checks that a library that the cache
// lists is met, and that only the other library is named. It runs with a copy
// of Basalt that has no folder, and with no copy.
func TestBasaltNeedsKeepsThePresentLibrary(t *testing.T) {
	onlyCublas := func(flag uint32) fakeEnv {
		env := healthyEnvFor(flag)
		env.cache = loaderCache(
			loaderEntry{flag, cublasLibrary, "/example/cuda/lib/" + cublasLibrary},
			loaderEntry{flag, glibcLibrary, "/example/lib/" + glibcLibrary},
			loaderEntry{flag, stdcxxLibrary, "/example/lib/" + stdcxxLibrary},
		)
		return env
	}
	for _, p := range []struct {
		name    string
		flag    uint32
		profile machine.Profile
	}{
		{"x86-64", 0x0303, rtxLinuxProfile()},
		{"an RTX Spark under WSL2", 0x0a03, sparkBlackwellWSL2()},
	} {
		t.Run(p.name+" with a copy", func(t *testing.T) {
			r := runBasaltWith(t, onlyCublas(p.flag), p.profile, "", copiesRead(copyRecord()), fakeFolders{})
			if r.Status != apitypes.DoctorFail {
				t.Errorf("status = %s, want fail (summary %q)", r.Status, r.Summary)
			}
			if !strings.Contains(r.Summary, "lacks what Basalt needs: "+cublasLtLibrary+".") {
				t.Errorf("summary = %q, want only %s named", r.Summary, cublasLtLibrary)
			}
			if got := rowValue(r, cublasLibrary); got != "found" {
				t.Errorf("%s row = %q, want found", cublasLibrary, got)
			}
			if got := rowValue(r, cublasLtLibrary); got != "missing" {
				t.Errorf("%s row = %q, want missing", cublasLtLibrary, got)
			}
		})
		t.Run(p.name+" without a copy", func(t *testing.T) {
			r := runBasaltWith(t, onlyCublas(p.flag), p.profile, "", copiesRead(), fakeFolders{})
			if r.Status != apitypes.DoctorInfo {
				t.Errorf("status = %s, want info (summary %q)", r.Status, r.Summary)
			}
			if !strings.Contains(r.Summary, "This system lacks "+cublasLtLibrary+" for now.") {
				t.Errorf("summary = %q, want only %s named", r.Summary, cublasLtLibrary)
			}
			if got := rowValue(r, cublasLibrary); got != "found" {
				t.Errorf("%s row = %q, want found", cublasLibrary, got)
			}
			if got := rowValue(r, cublasLtLibrary); got != "missing" {
				t.Errorf("%s row = %q, want missing", cublasLtLibrary, got)
			}
		})
	}
}

// TestRefusalKeepsTheWordsOfTheFolderCheck checks that a refusal of the folder
// check keeps the case of its first letter, such as a file name, and a first
// letter that is not ASCII.
func TestRefusalKeepsTheWordsOfTheFolderCheck(t *testing.T) {
	for _, msg := range []string{
		"libcublas.so.13 in the folder spork-cublas is a link that leads out of the folder.",
		"élément of the folder check is refused.",
	} {
		r := runBasaltWith(t, noCuBLASEnv(0x0303), rtxLinuxProfile(), "", copiesRead(copyRecord()),
			fakeFolders{copyErr: errors.New(msg)})
		want := "Spork refused a cuBLAS folder: " + msg
		if !strings.Contains(r.Explanation, want) {
			t.Errorf("explanation = %q, want it to hold %q", r.Explanation, want)
		}
	}
}

// TestBasaltNeedsSaysWhenCopiesAreNotRead checks that a system with both
// libraries and an unreadable record is ok, and that the row says the copies
// were not read, without a path.
func TestBasaltNeedsSaysWhenCopiesAreNotRead(t *testing.T) {
	cb := cublasRead{Copies: copiesUnread, Folder: fakeFolders{}.folder}
	r := basaltNeeds(fixedProfile(rtxLinuxProfile()), healthyEnv(), cb).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("status = %s, want ok (summary %q)", r.Status, r.Summary)
	}
	const want = "the system, version not known, copies of Basalt not read"
	if got := rowValue(r, cublasSourceLabel); got != want {
		t.Errorf("source row = %q, want %q", got, want)
	}
	if strings.Contains(resultText(r), "/example") {
		t.Errorf("the finding shows a folder: %q", resultText(r))
	}
}
