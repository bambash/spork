package doctor

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// The needs of Basalt on Linux (docs/guide/install.md): the two CUDA 13 cuBLAS
// libraries, glibc 2.38, GLIBCXX_3.4.32 of libstdc++, and a Blackwell GPU. The
// libraries are read for the processor of the system.
const (
	cublasLibrary   = "libcublas.so.13"
	cublasLtLibrary = "libcublasLt.so.13"
	glibcLibrary    = "libc.so.6"
	glibcSymbol     = "GLIBC_2.38"
	stdcxxLibrary   = "libstdc++.so.6"
	stdcxxSymbol    = "GLIBCXX_3.4.32"
)

// The sentences that say what to do for a missing need. Each is shown once.
const (
	// fixCuBLAS names the loader cache, which this check reads, and the folder
	// of engines.cublas_dir, which it does not read.
	fixCuBLAS = `Install the cuBLAS package of CUDA 13, then run "sudo ldconfig". The output of "ldconfig -p" must list libcublas.so.13 and libcublasLt.so.13. ` +
		`Or name a folder that holds both libraries with "spork config set engines.cublas_dir <folder>", then restart Spork. ` +
		`This check reads only the loader cache, so it does not read that folder.`
	fixGlibc  = "Basalt does not start with an older glibc. Use a newer release of your distribution."
	fixStdcxx = "Basalt needs the libstdc++ of GCC 13.2 or newer. Use a newer release of your distribution."
	fixGPU    = "Basalt runs on Blackwell GPUs only. The NVIDIA tool names the GPU %q."
	// fixNoGPU is the fix when the NVIDIA tool names no GPU.
	fixNoGPU = "Basalt runs on Blackwell GPUs only. Spork found no NVIDIA GPU."
	// folderSummary and folderText say that a library is not in the loader cache
	// while the setting engines.cublas_dir names a folder for it.
	folderSummary = "Spork does not read the folder of engines.cublas_dir, so it cannot tell whether Basalt finds cuBLAS there."
	folderText    = "The setting engines.cublas_dir names a folder for cuBLAS. This check reads only the loader cache, so it cannot tell whether that folder holds both libraries."
	// guideText points to the install guide, which lists the needs.
	guideText = "The install guide lists the needs: " + linuxInstallGuide + "."
	// pinnedText is the limit of WSL2 that the platform guide of Basalt names.
	pinnedText = "Under WSL2, CUDA can fail to pin memory even when RAM is free, so a load that keeps a part of the model in RAM can fail. " +
		"The platform guide of Basalt describes the limit: " + basaltPlatformGuide + "#wsl2."
	// readText is the sentence that says how Spork reads the libraries.
	readText = `Spork reads the libraries from /etc/ld.so.cache, the list that ldconfig makes. Compare the output of "ldconfig -p" with the needs.`
)

// needState is what a check read for one need.
type needState int

const (
	// needMet: the system has the need.
	needMet needState = iota
	// needMissing: the system lacks the need.
	needMissing
	// needUnread: Spork could not read whether the system has the need.
	needUnread
	// needFolder: the loader cache lacks the library, and the setting
	// engines.cublas_dir names a folder for it. This check does not read the
	// folder, so the need is neither met nor missing.
	needFolder
)

// need is one thing that Basalt needs, as the check read it.
type need struct {
	// label is the name of the evidence row.
	label string
	// value is the value of the evidence row.
	value string
	// name is the name of the need in the summary of a missing need.
	name  string
	state needState
	// fix is the sentence that says what to do when the need is missing.
	fix string
}

// basaltNeeds checks what the Linux archive of Basalt needs from the system.
// It reads files only: the loader cache, the libraries that the cache names,
// and the GPU name of the machine profile. It runs no program. cublasDir is
// the value of engines.cublas_dir: only whether it is set matters here, since
// this check does not read the folder. A need that Spork cannot read is a
// warning; a need that is missing is a failure.
func basaltNeeds(profile *profileSource, env EnvFacts, cublasDir string) Check {
	return Check{
		ID: "runtime.basalt", Title: "What Basalt needs from the system", Group: GroupRuntimes,
		Run: func(ctx context.Context) Result {
			p, err := profile.get(ctx)
			switch {
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the machine profile, so it skips this check.",
					Explanation: seeIdentity}
			case !basaltOK(p) && p.Verdict.Kind == machine.VerdictUnknown:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot tell what kind of machine this is, so it skips this check.",
					Explanation: seeIdentity}
			case !basaltOK(p):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check is for Linux x86-64 with an NVIDIA RTX GPU and for an RTX Spark under WSL2, and this machine is neither.",
					Explanation: seeIdentity}
			case env == nil:
				return noEnvFacts()
			}
			needs, gpuUnknown := readBasaltNeeds(env, p, cublasDir != "")
			return judgeBasaltNeeds(needs, gpuUnknown, p)
		},
	}
}

// basaltOK reports whether the profile has a Basalt archive that this check
// reads the needs of.
func basaltOK(p machine.Profile) bool {
	_, ok := basaltArch(p)
	return ok
}

// readBasaltNeeds reads each need for the processor of the system. folderSet
// says that engines.cublas_dir is set. gpuUnknown says that no GPU of the
// profile is a Blackwell GPU, and that Spork does not know the generation of
// one. The caller checks basaltOK first.
func readBasaltNeeds(env EnvFacts, p machine.Profile, folderSet bool) ([]need, bool) {
	gpu, gpuUnknown := gpuNeed(p)
	arch, _ := basaltArch(p)
	libs, err := cacheLibraries(env, arch)
	lib := func(name, fix string) need {
		n := need{label: name, name: name, fix: fix}
		if err != nil {
			n.state, n.value = needUnread, "not read"
			return n
		}
		if folderSet && len(libs[name]) == 0 {
			n.state, n.value = needFolder, "not in the loader cache, and engines.cublas_dir is set"
			return n
		}
		n = libraryNeed(env, libs, name)
		n.fix = fix
		return n
	}
	ver := func(label, file, symbol, name, fix string) need {
		n := need{label: label, name: name, fix: fix}
		if err != nil {
			n.state, n.value = needUnread, "not read"
			return n
		}
		n = versionNeed(env, libs, label, file, symbol, name)
		n.fix = fix
		return n
	}
	needs := []need{
		lib(cublasLibrary, fixCuBLAS),
		lib(cublasLtLibrary, fixCuBLAS),
		ver("glibc", glibcLibrary, glibcSymbol, "glibc 2.38", fixGlibc),
		ver("libstdc++", stdcxxLibrary, stdcxxSymbol, "GLIBCXX_3.4.32 of libstdc++", fixStdcxx),
		gpu,
	}
	return needs, gpuUnknown
}

// cacheLibraries reads the loader cache and returns the libraries of the
// processor goarch in it.
func cacheLibraries(env EnvFacts, goarch string) (map[string][]string, error) {
	cache, err := env.LoaderCache()
	if err != nil {
		return nil, fmt.Errorf("read the loader cache: %w", err)
	}
	return machine.LoaderLibraries(cache, goarch)
}

// existingPath returns the first path whose file exists.
func existingPath(env EnvFacts, paths []string) (string, bool) {
	for _, p := range paths {
		if env.FileExists(p) {
			return p, true
		}
	}
	return "", false
}

// libraryNeed reports whether the cache lists the library and its file exists.
// A library that the cache does not list is missing. So is one whose file is
// gone, because the cache can be older than the disk.
func libraryNeed(env EnvFacts, libs map[string][]string, name string) need {
	n := need{label: name, name: name}
	paths := libs[name]
	switch {
	case len(paths) == 0:
		n.state, n.value = needMissing, "missing"
	default:
		if _, ok := existingPath(env, paths); !ok {
			n.state, n.value = needMissing, "in the list, and the file is gone"
			return n
		}
		n.state, n.value = needMet, "found"
	}
	return n
}

// versionNeed reports whether the library that the cache names defines the
// version symbol. Its value names the newest version of its kind, and the
// version that Basalt needs.
func versionNeed(env EnvFacts, libs map[string][]string, label, file, symbol, name string) need {
	n := need{label: label, name: name}
	paths := libs[file]
	if len(paths) == 0 {
		n.state, n.value = needMissing, "missing"
		return n
	}
	path, ok := existingPath(env, paths)
	if !ok {
		n.state, n.value = needMissing, "in the list, and the file is gone"
		return n
	}
	names, err := env.LibraryVersions(path)
	if err != nil {
		n.state, n.value = needUnread, "not read"
		return n
	}
	newest := newestVersion(names, versionPrefix(symbol))
	if newest == "" {
		newest = "none found"
	}
	n.value = newest + ", " + symbol + " needed"
	if slices.Contains(names, symbol) {
		n.state = needMet
	} else {
		n.state = needMissing
	}
	return n
}

// versionPrefix returns the kind of a version, such as "GLIBC_" for
// "GLIBC_2.38".
func versionPrefix(symbol string) string {
	return symbol[:strings.IndexByte(symbol, '_')+1]
}

// newestVersion returns the highest of the names with the prefix, compared by
// its numbers, or an empty text. A name whose rest is not numbers, such as
// GLIBC_PRIVATE, is skipped.
func newestVersion(names []string, prefix string) string {
	best := ""
	var bestNums []int
	for _, name := range names {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		nums, ok := versionNumbers(rest)
		if !ok {
			continue
		}
		if best == "" || slices.Compare(nums, bestNums) > 0 {
			best, bestNums = name, nums
		}
	}
	return best
}

// versionNumbers reads a version such as "2.38" as its numbers. It reports
// false for any other text.
func versionNumbers(text string) ([]int, bool) {
	var nums []int
	for _, field := range strings.Split(text, ".") {
		if field == "" || strings.Trim(field, "0123456789") != "" {
			return nil, false
		}
		n, err := strconv.Atoi(field)
		if err != nil {
			return nil, false
		}
		nums = append(nums, n)
	}
	return nums, true
}

// gpuGeneration is the generation of an NVIDIA GPU, as its name says it.
type gpuGeneration int

const (
	// generationUnknown: the name does not say the generation.
	generationUnknown gpuGeneration = iota
	// generationBlackwell: a Blackwell GPU.
	generationBlackwell
	// generationOlder: a GPU of an older generation than Blackwell.
	generationOlder
)

// The names of NVIDIA's list of CUDA GPUs (https://developer.nvidia.com/cuda-gpus)
// that the rule reads. A name that matches no pattern is not known.
var (
	blackwellName = regexp.MustCompile(`\bBlackwell\b|\bRTX 50[5-9]0\b|\bRTX Spark\b`)
	olderName     = regexp.MustCompile(`\bAda\b|\bRTX [234]0[5-9]0\b|\bRTX A\d{3,4}\b`)
)

// generationOf reads the generation of a GPU from its name. The check never
// guesses: a name that matches no pattern is generationUnknown.
func generationOf(name string) gpuGeneration {
	switch {
	case blackwellName.MatchString(name):
		return generationBlackwell
	case olderName.MatchString(name):
		return generationOlder
	}
	return generationUnknown
}

// gpusOf returns the GPU that Spork uses first, then the others.
func gpusOf(p machine.Profile) []machine.GPU {
	var out []machine.GPU
	if p.GPU != nil {
		out = append(out, *p.GPU)
	}
	return append(out, p.OtherGPUs...)
}

// chosenGPU returns the GPU that the finding names: the first Blackwell GPU,
// else the first GPU of unknown generation, else the first GPU. gpus must not
// be empty.
func chosenGPU(gpus []machine.GPU) (machine.GPU, gpuGeneration) {
	for _, want := range []gpuGeneration{generationBlackwell, generationUnknown} {
		for _, g := range gpus {
			if generationOf(g.Name) == want {
				return g, want
			}
		}
	}
	return gpus[0], generationOf(gpus[0].Name)
}

// gpuNeed reads the GPU need. One Blackwell GPU is enough, so the need is
// missing only when every GPU is older. unknown says that no GPU is a Blackwell
// GPU, and that the generation of one is not known.
func gpuNeed(p machine.Profile) (n need, unknown bool) {
	n = need{label: "GPU", name: "a Blackwell GPU"}
	gpus := gpusOf(p)
	if len(gpus) == 0 {
		n.state, n.value, n.fix = needMissing, "no NVIDIA GPU", fixNoGPU
		return n, false
	}
	g, gen := chosenGPU(gpus)
	switch gen {
	case generationBlackwell:
		n.state, n.value = needMet, g.Name+", Blackwell"
	case generationOlder:
		n.state, n.value, n.fix = needMissing, g.Name+", older than Blackwell", fmt.Sprintf(fixGPU, g.Name)
	default:
		n.state, n.value = needMet, g.Name+", generation not known"
		return n, true
	}
	return n, false
}

// judgeBasaltNeeds gives the finding of the needs. It names each missing need
// in the summary, and gives the fix of each once. The status is fail when a
// need is missing, warn when one is unread, and info when the GPU generation
// is unknown or the system runs under WSL2. Otherwise it is ok.
func judgeBasaltNeeds(needs []need, gpuUnknown bool, p machine.Profile) Result {
	wsl2, known := underWSL2(p)
	r := Result{FieldNote: "FN-49"}
	var missing, fixes []string
	unread := 0
	folder := false
	for _, n := range needs {
		r.Evidence = append(r.Evidence, apitypes.DoctorEvidence{Label: n.label, Value: n.value})
		switch n.state {
		case needMissing:
			missing = append(missing, n.name)
			if !slices.Contains(fixes, n.fix) {
				fixes = append(fixes, n.fix)
			}
		case needUnread:
			unread++
		case needFolder:
			folder = true
		}
	}
	r.Evidence = append(r.Evidence, apitypes.DoctorEvidence{Label: "WSL2", Value: wsl2Text(wsl2, known)})
	switch {
	case len(missing) > 0:
		r.Status = apitypes.DoctorFail
		r.Summary = "This system lacks what Basalt needs: " + strings.Join(missing, ", ") + "."
		r.Explanation = strings.Join(append(fixes, guideText), " ")
		if wsl2 {
			r.Explanation += " " + pinnedText
		}
	case unread > 0:
		r.Status = apitypes.DoctorWarn
		r.Summary = "Spork could not read everything that Basalt needs from this system."
		r.Explanation = readText + " " + guideText
	case folder:
		r.Status = apitypes.DoctorInfo
		r.Summary = folderSummary
		r.Explanation = folderText + " " + guideText
		if wsl2 {
			r.Explanation += " " + pinnedText
		}
	case gpuUnknown:
		g, _ := chosenGPU(gpusOf(p))
		r.Status = apitypes.DoctorInfo
		r.Summary = "The libraries for Basalt are here. Spork cannot tell whether the GPU is a Blackwell GPU."
		r.Explanation = fmt.Sprintf("Basalt needs a Blackwell GPU. Spork does not know the generation of the %q. %s", g.Name, guideText)
		if wsl2 {
			r.Explanation += " " + pinnedText
		}
	case wsl2:
		r.Status = apitypes.DoctorInfo
		r.Summary = "This system has what Basalt needs. WSL2 limits the RAM that CUDA can pin."
		r.Explanation = pinnedText
	default:
		r.Status = apitypes.DoctorOK
		r.Summary = "This system has what Basalt needs."
	}
	return r
}
