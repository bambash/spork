package basalt

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// The codes of the problems that Probe finds.
const (
	// ProblemNotRunning means that the program did not start.
	ProblemNotRunning = "engine_not_running"
	// ProblemNoAnswer means that the program did not answer in time.
	ProblemNoAnswer = "engine_no_answer"
	// ProblemExit means that the program ended with an error.
	ProblemExit = "engine_exit_error"
	// ProblemVersion means that the program answered with text that is not
	// a version.
	ProblemVersion = "engine_version_unreadable"
	// ProblemPythonMissing means that the Python environment of the install
	// is missing.
	ProblemPythonMissing = "python_env_missing"
	// ProblemCublasMissing means that a cuBLAS library is neither beside the
	// program nor in a folder of the search path.
	ProblemCublasMissing = "library_missing"
	// ProblemVisionMissing means that the vision sidecar is missing.
	ProblemVisionMissing = "vision_sidecar_missing"
)

// cublasLibraries are the libraries that the release archive does not hold
// and that the engine needs at its first matrix product (FN-32).
func cublasLibraries() []string { return []string{"cublas64_13.dll", "cublasLt64_13.dll"} }

// pythonExecutable returns the Python of the environment in root. Windows has
// its own layout, and every other system has the Unix one, as in
// executableNameForGOOS.
func pythonExecutable(root, goos string) string {
	if goos == "windows" {
		return filepath.Join(root, ".venv", "Scripts", "python.exe")
	}
	return filepath.Join(root, ".venv", "bin", "python")
}

// visionExecutable returns the file name of the vision sidecar, by the rule of
// pythonExecutable.
func visionExecutable(goos string) string {
	if goos == "windows" {
		return "basalt-vision.exe"
	}
	return "basalt-vision"
}

// versionAnswer is the one line that "basalt --version" prints: three
// numbers, an optional "v" in front and an optional suffix that a fork may
// add. From Basalt 0.11.0 a build identifier in round brackets follows after
// one space. The first group is the version without it.
var versionAnswer = regexp.MustCompile(`^(v?\d+\.\d+\.\d+(?:[-+.][0-9A-Za-z.+-]{0,40})?)(?: \([0-9A-Za-z][0-9A-Za-z._+-]{0,39}\))?$`)

// Probe looks at one folder and describes the copy of Basalt in it. The
// folder is the install root, or its bin folder: the answer holds the root
// in both cases. A folder with no launcher gives CodeNotAnInstall.
//
// Probe runs "basalt --version" and looks at files. It never runs "serve",
// "doctor" or "config check", and never runs Python.
//
// A copy that cannot serve is broken: its launcher does not answer, or it has
// no Python environment. On Windows, a missing cuBLAS library also makes the
// copy broken. Linux leaves that check to Basalt's doctor, which knows the
// system loader. A copy that can serve with a part missing is degraded: the
// vision sidecar is optional, because "vision dynamic" encodes inside the
// engine.
func (a *Adapter) Probe(ctx context.Context, dir string) (engine.Installation, error) {
	root, exe, ok := a.findRoot(dir)
	if !ok {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the folder holds no copy of Basalt: there is no %s in it", filepath.Join("bin", a.executableName()))
	}
	inst := engine.Installation{Engine: engine.Basalt, Root: root, Executable: exe, Health: engine.HealthOK}

	env, err := a.scrubbedEnv()
	if err != nil {
		return engine.Installation{}, err
	}
	var broken, degraded []engine.Problem

	version, problem := a.readVersion(ctx, exe, root, env)
	if err := ctx.Err(); err != nil {
		return engine.Installation{}, err
	}
	inst.Version = version
	if problem != nil {
		broken = append(broken, *problem)
	}
	if !a.isFile(pythonExecutable(root, a.goos)) {
		broken = append(broken, engine.Problem{Code: ProblemPythonMissing, Message: "The Python environment of this copy is missing. " +
			"Run \"uv sync --locked\" in the install folder, or let Spork repair the install."})
	}
	if a.goos == "windows" {
		for _, lib := range a.missingLibraries(filepath.Dir(exe), envValue(env, "PATH")) {
			broken = append(broken, engine.Problem{Code: ProblemCublasMissing, Message: "The library " + lib + " is not beside basalt.exe and not in a folder of the search path. " +
				"Copy the cuBLAS 13 libraries for Windows on Arm next to basalt.exe, or let Spork repair the install."})
		}
	}
	vision := visionExecutable(a.goos)
	if !a.isFile(filepath.Join(filepath.Dir(exe), vision)) {
		degraded = append(degraded, engine.Problem{Code: ProblemVisionMissing, Message: vision + " is missing from the bin folder. " +
			"Models still serve, and images work with \"vision dynamic\" only."})
	}

	inst.Problems = slices.Concat(broken, degraded)
	switch {
	case len(broken) > 0:
		inst.Health = engine.HealthBroken
	case len(degraded) > 0:
		inst.Health = engine.HealthDegraded
	}
	return inst, nil
}

// findRoot returns the install root and the launcher of a folder that is a
// root or its bin folder.
func (a *Adapter) findRoot(dir string) (root, exe string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return "", "", false
	}
	name := a.executableName()
	if a.isFile(filepath.Join(dir, "bin", name)) {
		return dir, filepath.Join(dir, "bin", name), true
	}
	if strings.EqualFold(filepath.Base(dir), "bin") && a.isFile(filepath.Join(dir, name)) {
		return filepath.Dir(dir), filepath.Join(dir, name), true
	}
	return "", "", false
}

// readVersion runs "basalt --version" and returns the version, or a problem.
func (a *Adapter) readVersion(ctx context.Context, exe, root string, env []string) (string, *engine.Problem) {
	program := filepath.Base(exe)
	res, err := a.runner.Run(ctx, Command{
		Path: exe, Args: []string{"--version"}, Dir: root, Env: env,
		Timeout: versionTimeout, MaxOutput: 4 << 10,
	})
	switch {
	case ctx.Err() != nil:
		return "", nil
	case errors.Is(err, ErrTimeout):
		return "", &engine.Problem{Code: ProblemNoAnswer, Message: program + " did not answer \"--version\" in time. " +
			"Run it by hand to see why, or reinstall the engine."}
	case err != nil:
		return "", &engine.Problem{Code: ProblemNotRunning, Message: program + " does not start. " +
			"The file may be damaged, or it may be built for another processor. Reinstall the engine."}
	case res.ExitCode != 0:
		return "", &engine.Problem{Code: ProblemExit, Message: program + " ended with an error when asked for its version. " +
			"Run it by hand to see why, or reinstall the engine."}
	}
	answer := res.Stdout
	if len(strings.TrimSpace(string(answer))) == 0 {
		answer = res.Stderr
	}
	m := versionAnswer.FindStringSubmatch(strings.TrimSpace(string(answer)))
	if m == nil {
		return "", &engine.Problem{Code: ProblemVersion, Message: program + " answered \"--version\" with text that is not a version, so it may not be Basalt. " +
			"Check the install folder, or reinstall the engine."}
	}
	return m[1], nil
}

// missingLibraries returns the cuBLAS libraries that are neither in binDir
// nor in a folder of the search path.
func (a *Adapter) missingLibraries(binDir, searchPath string) []string {
	folders := append([]string{binDir}, filepath.SplitList(searchPath)...)
	var missing []string
	for _, lib := range cublasLibraries() {
		found := false
		for _, folder := range folders {
			folder = strings.Trim(folder, `"`)
			if folder != "" && filepath.IsAbs(folder) && a.isFile(filepath.Join(folder, lib)) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, lib)
		}
	}
	return missing
}

// envValue returns the value of a variable in a list of NAME=value entries.
// Names compare without case, as Windows compares them.
func envValue(env []string, name string) string {
	for _, entry := range env {
		if n, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(n, name) {
			return v
		}
	}
	return ""
}
