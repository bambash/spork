package doctor

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/enginemgr"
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
	// cublasSourceLabel is the label of the evidence row of the source of the
	// cuBLAS libraries.
	cublasSourceLabel = "cuBLAS source"
	// loaderVariable is the variable that a start of Basalt sets for the loader.
	loaderVariable = "LD_LIBRARY_PATH"
	// versionUnknown is the value of a cuBLAS version that the name does not give.
	versionUnknown = "version not known"
)

// The sentences that say what to do for a missing need, or for a refused
// folder. Each is shown once.
const (
	// fixCuBLAS is the fix when the system has no cuBLAS library and a copy of
	// Basalt has none. The copy goes first, because an install of a version
	// whose folder exists is refused.
	fixCuBLAS = "Remove this copy of Basalt on the Engines tab of the Models page and install it again. The install downloads the cuBLAS libraries and needs no root. " +
		`Or set engines.cublas_dir to a folder that holds libcublas.so.13 and libcublasLt.so.13. ` +
		`Or install the cuBLAS package of CUDA 13 and run "sudo ldconfig".`
	// fixSettingRefused is the fix when the folder of engines.cublas_dir is refused.
	fixSettingRefused = `Correct the setting engines.cublas_dir, or empty it with "spork config set engines.cublas_dir ''", then restart Spork.`
	// fixCopyRefused is the fix when the folder of a copy of Basalt is refused.
	fixCopyRefused = "Remove this copy of Basalt on the Engines tab of the Models page and install it again."
	fixGlibc       = "Basalt does not start with an older glibc. Use a newer release of your distribution."
	fixStdcxx      = "Basalt needs the libstdc++ of GCC 13.2 or newer. Use a newer release of your distribution."
	fixGPU         = "Basalt runs on Blackwell GPUs only. The NVIDIA tool names the GPU %q."
	// fixNoGPU is the fix when the NVIDIA tool names no GPU.
	fixNoGPU = "Basalt runs on Blackwell GPUs only. Spork found no NVIDIA GPU."
	// settingRefusedSummary and copyRefusedSummary say that a folder for the
	// cuBLAS libraries is refused. They hold no path.
	settingRefusedSummary = "The folder of engines.cublas_dir cannot be used for Basalt."
	copyRefusedSummary    = "The cuBLAS folder of this copy of Basalt cannot be used."
	// needLaterSummary says that no cuBLAS library exists yet, and that no
	// failure follows: the install of Basalt downloads them.
	needLaterSummary = "This system has no cuBLAS libraries yet. The install of Basalt downloads them."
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
	// needLater: the system has no cuBLAS library yet, and no copy of Basalt
	// needs one. That is information, not a failure.
	needLater
	// needRefused: the folder that a start would use for the library is
	// refused, so the library is not used. The source row says why.
	needRefused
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

// cublasRead is what the check reads of the cuBLAS libraries. The check asks
// the same functions as a start, so both decide one folder.
type cublasRead struct {
	// Setting is engines.cublas_dir. It is empty when the setting is not set.
	Setting string
	// Copies returns the copies of Basalt, the ID of the saved default copy,
	// and an error when the record cannot be read. Nil means that the check
	// has no record, so it cannot tell whether a copy exists.
	Copies func(ctx context.Context) ([]enginemgr.Record, string, error)
	// Folder returns the folder that a start sets for the loader. With an
	// empty root it is the folder of the setting, else the folder of the copy
	// at root. It returns "" when the loader searches the system, and an error
	// when the folder is refused.
	Folder func(root, setting string) (string, error)
}

// cublasReadOf returns what the check reads of the cuBLAS libraries for the
// configuration and the engine records. Engines nil means that the check has
// no record.
func cublasReadOf(cfg config.Config, engines *EngineSource) cublasRead {
	cb := cublasRead{Setting: cfg.Engines.CublasDir, Folder: basaltFolder}
	if engines != nil && engines.Copies != nil {
		cb.Copies = func(ctx context.Context) ([]enginemgr.Record, string, error) {
			return engines.Copies(ctx, engine.Basalt)
		}
	}
	return cb
}

// basaltFolder returns the folder that a start of Basalt on Linux sets for the
// loader, as the adapter of Basalt gives it. The check and a start use this one
// rule. It runs no program: the adapter reads the folder and the links only.
func basaltFolder(root, setting string) (string, error) {
	a := basalt.New(basalt.Options{GOOS: "linux", CublasDir: setting})
	env, err := a.DoctorEnv(root, nil)
	if err != nil {
		return "", err
	}
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, loaderVariable+"="); ok {
			return value, nil
		}
	}
	return "", nil
}

// cublasKind is the source that a start of Basalt uses for the cuBLAS libraries.
type cublasKind int

const (
	// cublasUnread: Spork cannot tell which source a start uses.
	cublasUnread cublasKind = iota
	// cublasSetting: the folder of engines.cublas_dir passes the check.
	cublasSetting
	// cublasCopy: the folder of the copy that a start uses passes the check.
	cublasCopy
	// cublasSystem: the loader cache of the system lists both libraries.
	cublasSystem
	// cublasRefused: the folder of the setting, or of the copy, is refused.
	cublasRefused
	// cublasNone: the system has no library, and a copy of Basalt has none.
	cublasNone
	// cublasNoneYet: the system has no library, and no copy of Basalt exists.
	cublasNoneYet
)

// cublasFind is what the check found for the source of the cuBLAS libraries.
type cublasFind struct {
	kind cublasKind
	// value is the value of the evidence row. It holds no path.
	value string
	// summary, reason and fix are set for a refused folder. reason is the
	// refusal in words, which hold no path.
	summary, reason, fix string
}

// findCublas finds the source that a start of Basalt uses for the cuBLAS
// libraries, in the order of a start: the folder of the setting, then the
// folder of the copy that a start uses, then the loader cache of the system.
// libsErr is the error of the loader cache.
func findCublas(ctx context.Context, env EnvFacts, cb cublasRead, libs map[string][]string, libsErr error) cublasFind {
	if cb.Setting != "" {
		folder, err := cb.Folder("", cb.Setting)
		switch {
		case err != nil:
			return cublasFind{kind: cublasRefused, value: "refused", summary: settingRefusedSummary,
				reason: refusal(err), fix: fixSettingRefused}
		case folder != "":
			return cublasFind{kind: cublasSetting, value: "the folder of engines.cublas_dir, " +
				cublasVersion(env, filepath.Join(folder, cublasLibrary))}
		}
	}
	known := cb.Copies != nil
	var copies []enginemgr.Record
	var saved string
	if known {
		var err error
		copies, saved, err = cb.Copies(ctx)
		known = err == nil
	}
	chosen, hasCopy := startCopy(copies, saved)
	if known && hasCopy && chosen.Root != "" {
		folder, err := cb.Folder(chosen.Root, "")
		switch {
		case err != nil:
			return cublasFind{kind: cublasRefused, value: "refused", summary: copyRefusedSummary,
				reason: refusal(err), fix: fixCopyRefused}
		case folder != "":
			return cublasFind{kind: cublasCopy, value: "the install of Basalt" + packageSuffix(chosen)}
		}
	}
	if libsErr == nil && bothLibraries(env, libs) {
		path, _ := existingPath(env, libs[cublasLibrary])
		value := "the system, " + cublasVersion(env, path)
		if !known {
			// The copies can hold the libraries that a start would use, so the
			// row says that they were not read.
			value += ", copies of Basalt not read"
		}
		return cublasFind{kind: cublasSystem, value: value}
	}
	switch {
	case !known, libsErr != nil:
		return cublasFind{kind: cublasUnread, value: "not read"}
	case hasCopy:
		return cublasFind{kind: cublasNone, value: "none"}
	}
	return cublasFind{kind: cublasNoneYet, value: "none yet"}
}

// packageSuffix names the package that the install recorded for the libraries
// of a copy. It is empty when the install recorded none.
func packageSuffix(r enginemgr.Record) string {
	if r.Managed == nil || r.Managed.LibrariesPackage == "" {
		return ""
	}
	return ", " + r.Managed.LibrariesPackage
}

// bothLibraries reports whether the loader cache lists both libraries and
// their files exist.
func bothLibraries(env EnvFacts, libs map[string][]string) bool {
	for _, name := range []string{cublasLibrary, cublasLtLibrary} {
		if _, ok := existingPath(env, libs[name]); !ok {
			return false
		}
	}
	return true
}

// cublasVersion returns the version of the cuBLAS library at path, when the
// name of the file that it leads to gives one, such as libcublas.so.13.11.0.59.
// A name that gives only the major version gives versionUnknown.
func cublasVersion(env EnvFacts, path string) string {
	name, err := env.LinkTarget(path)
	if err != nil {
		return versionUnknown
	}
	v, ok := strings.CutPrefix(name, "libcublas.so.")
	if !ok {
		return versionUnknown
	}
	nums, ok := versionNumbers(v)
	if !ok || len(nums) < 2 || nums[0] != 13 {
		return versionUnknown
	}
	return v
}

// refusal returns the reason that Spork gives for a refused folder. The text of
// the folder check starts after a fixed phrase, so its first letter keeps its
// case, such as a file name, and a character that is not ASCII is not cut.
func refusal(err error) string {
	s := strings.TrimSpace(err.Error())
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return "Spork refused a cuBLAS folder: " + s
}

// basaltNeeds checks what the Linux archive of Basalt needs from the system.
// It reads files only: the loader cache, the libraries that the cache names,
// the folders that a start of Basalt would use, and the GPU name of the machine
// profile. It runs no program. A need that Spork cannot read is a warning; a
// need that is missing, or a folder that is refused, is a failure.
func basaltNeeds(profile *profileSource, env EnvFacts, cb cublasRead) Check {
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
			needs, find, gpuUnknown := readBasaltNeeds(ctx, env, p, cb)
			return judgeBasaltNeeds(needs, find, gpuUnknown, p)
		},
	}
}

// basaltOK reports whether the profile has a Basalt archive that this check
// reads the needs of.
func basaltOK(p machine.Profile) bool {
	_, ok := basaltArch(p)
	return ok
}

// readBasaltNeeds reads the source of the cuBLAS libraries and each need for
// the processor of the system. gpuUnknown says that no GPU of the profile is a
// Blackwell GPU, and that Spork does not know the generation of one. The caller
// checks basaltOK first.
func readBasaltNeeds(ctx context.Context, env EnvFacts, p machine.Profile, cb cublasRead) ([]need, cublasFind, bool) {
	gpu, gpuUnknown := gpuNeed(p)
	arch, _ := basaltArch(p)
	libs, err := cacheLibraries(env, arch)
	find := findCublas(ctx, env, cb, libs, err)
	lib := func(name string) need {
		n := need{label: name, name: name, fix: fixCuBLAS}
		switch find.kind {
		case cublasSetting, cublasCopy:
			n.state, n.value = needMet, "found"
		case cublasSystem:
			n = libraryNeed(env, libs, name)
		case cublasRefused:
			n.state, n.value = needRefused, "not used"
		case cublasNone:
			n = libraryNeed(env, libs, name)
		case cublasNoneYet:
			n = libraryNeed(env, libs, name)
			if n.state == needMissing {
				n.state, n.value = needLater, "missing"
			}
		default:
			n.state, n.value = needUnread, "not read"
		}
		n.fix = fixCuBLAS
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
		lib(cublasLibrary),
		lib(cublasLtLibrary),
		ver("glibc", glibcLibrary, glibcSymbol, "glibc 2.38", fixGlibc),
		ver("libstdc++", stdcxxLibrary, stdcxxSymbol, "GLIBCXX_3.4.32 of libstdc++", fixStdcxx),
		gpu,
	}
	return needs, find, gpuUnknown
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

// judgeBasaltNeeds gives the finding of the needs. The status is fail when a
// need is missing or a folder is refused, warn when one is unread, and info
// when no cuBLAS library exists yet, when the GPU generation is unknown, or
// when the system runs under WSL2. Otherwise it is ok.
func judgeBasaltNeeds(needs []need, find cublasFind, gpuUnknown bool, p machine.Profile) Result {
	wsl2, known := underWSL2(p)
	r := Result{FieldNote: "FN-49"}
	r.Evidence = append(r.Evidence, apitypes.DoctorEvidence{Label: cublasSourceLabel, Value: find.value})
	var missing, fixes, later []string
	unread := 0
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
		case needLater:
			later = append(later, n.name)
		}
	}
	r.Evidence = append(r.Evidence, apitypes.DoctorEvidence{Label: "WSL2", Value: wsl2Text(wsl2, known)})
	refused := find.kind == cublasRefused
	switch {
	case refused || len(missing) > 0:
		r.Status = apitypes.DoctorFail
		var explain []string
		if refused {
			r.Summary = find.summary
			explain = append(explain, find.reason, find.fix)
		}
		if len(missing) > 0 {
			lacks := "This system lacks what Basalt needs: " + strings.Join(missing, ", ") + "."
			if refused {
				r.Summary += " " + lacks
			} else {
				r.Summary = lacks
			}
			explain = append(explain, fixes...)
		}
		explain = append(explain, guideText)
		if wsl2 {
			explain = append(explain, pinnedText)
		}
		r.Explanation = strings.Join(explain, " ")
	case unread > 0:
		r.Status = apitypes.DoctorWarn
		r.Summary = "Spork could not read everything that Basalt needs from this system."
		r.Explanation = readText + " " + guideText
	case len(later) > 0:
		r.Status = apitypes.DoctorInfo
		r.Summary = needLaterSummary
		if len(later) == 1 {
			r.Summary = "This system lacks " + later[0] + " for now. The install of Basalt downloads it."
		}
		r.Explanation = guideText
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
