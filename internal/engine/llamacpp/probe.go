package llamacpp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// The channels of llama.cpp.
const (
	// ChannelUpstream is the build of the llama.cpp project itself.
	ChannelUpstream = "upstream"
	// ChannelUnsloth is the build that the Unsloth team makes.
	ChannelUnsloth = "unsloth"
)

// The codes of the problems that Probe reports. They are stable.
const (
	ProblemCUDABackendMissing = "cuda_backend_missing"
	ProblemCUDARuntimeMissing = "cuda_runtime_missing"
	ProblemServerLibMissing   = "server_library_missing"
	ProblemNotRunnable        = "not_runnable"
	ProblemNoAnswer           = "no_answer"
	ProblemVersionUnreadable  = "version_unreadable"
	cudaBackendLibrary        = "ggml-cuda.dll"
	serverLibrary             = "llama-server-impl.dll"
	releaseLayout             = "build/bin/Release"
	sourceFile                = "UNSLOTH_PREBUILT_INFO.json"
	maxSourceFileBytes        = 1 << 20
	unslothRepoPrefix         = "unslothai/"
	upstreamRepoPrefix        = "ggml-org/"
	unslothBuildMark          = "compiled by the unsloth team"
	versionNew                = `(?m)^version:\s*\S+\s*\(build\s+(\d+),\s*commit\s+([0-9A-Za-z]+)\)`
	versionOld                = `(?m)^version:\s*(\d+)\s*\(([0-9A-Za-z]+)\)`
)

// cudaRuntime lists the runtime libraries that the CUDA backend needs, as
// patterns. The number in a file name changes with the CUDA version.
func cudaRuntime() []string {
	return []string{"cudart64_*.dll", "cublas64_*.dll", "cublasLt64_*.dll"}
}

var (
	versionNewRE = regexp.MustCompile(versionNew)
	versionOldRE = regexp.MustCompile(versionOld)
)

// Probe looks at one folder and describes the copy of llama.cpp in it. The
// folder holds llama-server.exe, or it is a root folder whose build\bin\Release
// holds it. Probe runs the program with --version and with nothing else. It
// never starts a server.
//
// Health: a copy that cannot run is broken. A copy that runs, and that would
// use the CPU only because the CUDA backend or its runtime libraries are not
// beside the program, is degraded: it can serve, slowly.
func (a *Adapter) Probe(ctx context.Context, dir string) (engine.Installation, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "", "the folder is not a path that Spork can read")
	}
	exe, ok := a.findExecutable(root)
	if !ok {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the folder holds no %s, and no %s in %s", ExecutableName, ExecutableName, filepath.FromSlash(releaseLayout))
	}
	inst := engine.Installation{Engine: engine.LlamaCpp, Root: root, Executable: exe, Channel: ChannelUpstream}
	exeDir := filepath.Dir(exe)
	names := a.listNames(exeDir)

	var problems []engine.Problem
	add := func(code, format string, args ...any) {
		problems = append(problems, engine.Problem{Code: code, Message: fmt.Sprintf(format, args...)})
	}

	var buildLine string
	if !names[serverLibrary] {
		// Running a program that cannot load its code can open a system error
		// window. The probe does not run it.
		add(ProblemServerLibMissing, "%s is missing beside %s, so the program cannot start. Install the copy again.", serverLibrary, ExecutableName)
	} else {
		out, err := a.run(ctx, exe, []string{"--version"}, a.versionTimeout)
		switch {
		case errors.Is(err, ErrTimedOut):
			add(ProblemNoAnswer, "%s did not answer within %d seconds. Check that nothing blocks it, then probe again.",
				ExecutableName, int(a.versionTimeout.Seconds()))
		case err != nil && ctx.Err() != nil:
			return engine.Installation{}, ctx.Err()
		case err != nil || out.ExitCode != 0:
			add(ProblemNotRunnable, "%s did not run, or it ended with an error. Check that the copy is complete and was made for this processor.", ExecutableName)
		default:
			// The version goes to standard error. Both streams are read.
			text := string(out.Stderr) + "\n" + string(out.Stdout)
			if version, ok := parseVersion(text); ok {
				inst.Version = version
				buildLine = strings.ToLower(text)
			} else {
				add(ProblemVersionUnreadable, "%s answered --version with a text that is not a llama.cpp version. The folder may hold another program.", ExecutableName)
			}
		}
	}
	inst.Channel = a.channel(root, exeDir, buildLine)

	if !names[cudaBackendLibrary] {
		add(ProblemCUDABackendMissing,
			"This copy has no CUDA backend (%s is not beside %s), so it runs on the CPU only. Install a CUDA build of llama.cpp to use the GPU.",
			cudaBackendLibrary, ExecutableName)
	} else if missing := a.missingRuntime(names); len(missing) > 0 {
		add(ProblemCUDARuntimeMissing,
			"The CUDA runtime libraries (%s) are not beside %s and not in a folder of PATH, so the GPU backend cannot load and the server runs on the CPU only. Copy them next to %s.",
			strings.Join(missing, ", "), ExecutableName, ExecutableName)
	}

	inst.Problems = problems
	inst.Health = engine.HealthOK
	for _, p := range problems {
		switch p.Code {
		case ProblemServerLibMissing, ProblemNotRunnable, ProblemNoAnswer, ProblemVersionUnreadable:
			inst.Health = engine.HealthBroken
		default:
			if inst.Health != engine.HealthBroken {
				inst.Health = engine.HealthDegraded
			}
		}
	}
	return inst, nil
}

// findExecutable returns the program of a copy: in the folder, or in the
// folder of the release layout below it.
func (a *Adapter) findExecutable(root string) (string, bool) {
	for _, dir := range []string{root, filepath.Join(root, filepath.FromSlash(releaseLayout))} {
		path := filepath.Join(dir, ExecutableName)
		if info, err := a.files.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

// listNames returns the names of the files in a folder, in lower case so that
// a match does not depend on the case that the file system keeps.
func (a *Adapter) listNames(dir string) map[string]bool {
	out := make(map[string]bool)
	entries, err := a.files.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			out[strings.ToLower(e.Name())] = true
		}
	}
	return out
}

// missingRuntime returns the patterns of the runtime libraries that are
// neither beside the program (names) nor in a folder of PATH.
func (a *Adapter) missingRuntime(names map[string]bool) []string {
	var path []map[string]bool
	loaded := false
	var missing []string
	for _, pattern := range cudaRuntime() {
		if matchesAny(names, pattern) {
			continue
		}
		if !loaded {
			for _, dir := range a.pathFolders() {
				path = append(path, a.listNames(dir))
			}
			loaded = true
		}
		found := false
		for _, folder := range path {
			if matchesAny(folder, pattern) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, pattern)
		}
	}
	return missing
}

// matchesAny reports whether a name in the set matches the pattern. The
// pattern has one star, and the names are in lower case.
func matchesAny(names map[string]bool, pattern string) bool {
	prefix, suffix, _ := strings.Cut(strings.ToLower(pattern), "*")
	for name := range names {
		if len(name) >= len(prefix)+len(suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// pathFolders returns the absolute folders of PATH of the Spork process. A
// relative entry is left out: it would name another folder after a change of
// the working directory.
func (a *Adapter) pathFolders() []string {
	var out []string
	for _, entry := range a.environ() {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || !strings.EqualFold(name, "PATH") {
			continue
		}
		for _, dir := range filepath.SplitList(value) {
			if dir != "" && filepath.IsAbs(dir) {
				out = append(out, dir)
			}
		}
	}
	return out
}

// parseVersion reads the version text of --version: the build number and the
// commit, as "b13504-53e4a1aa6".
func parseVersion(text string) (string, bool) {
	for _, re := range []*regexp.Regexp{versionNewRE, versionOldRE} {
		if m := re.FindStringSubmatch(text); m != nil {
			return "b" + m[1] + "-" + strings.ToLower(m[2]), true
		}
	}
	return "", false
}

// BuildNumber returns the build number of a version text that Probe made.
func BuildNumber(version string) (int, bool) {
	rest, ok := strings.CutPrefix(version, "b")
	if !ok {
		return 0, false
	}
	digits, _, _ := strings.Cut(rest, "-")
	n, err := strconv.Atoi(digits)
	return n, err == nil && n > 0
}

// channel names the source of a copy. A file of the copy that states its
// source decides. The build line decides when there is none.
func (a *Adapter) channel(root, exeDir, buildLine string) string {
	for _, dir := range []string{root, exeDir} {
		info, err := a.files.Stat(filepath.Join(dir, sourceFile))
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxSourceFileBytes {
			continue
		}
		data, err := a.files.ReadFile(filepath.Join(dir, sourceFile))
		if err != nil {
			continue
		}
		var src struct {
			Published string `json:"published_repo"`
			Binary    string `json:"binary_repo"`
		}
		if json.Unmarshal(data, &src) != nil {
			continue
		}
		for _, repo := range []string{src.Published, src.Binary} {
			switch repo = strings.ToLower(repo); {
			case strings.HasPrefix(repo, unslothRepoPrefix):
				return ChannelUnsloth
			case strings.HasPrefix(repo, upstreamRepoPrefix):
				return ChannelUpstream
			}
		}
	}
	if strings.Contains(buildLine, unslothBuildMark) {
		return ChannelUnsloth
	}
	return ChannelUpstream
}
