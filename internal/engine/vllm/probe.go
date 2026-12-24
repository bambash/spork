package vllm

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// The folders and files of a copy of the port.
const (
	venvDir      = ".venv"
	scriptsDir   = "Scripts"
	executable   = "vllm.exe"
	pythonExe    = "python.exe"
	venvConfig   = "pyvenv.cfg"
	distSuffix   = ".dist-info"
	distPrefix   = "vllm-"
	metadataFile = "METADATA"
)

// The codes of the problems that Probe finds.
const (
	ProblemVenvConfig      = "venv_config_unreadable"
	ProblemPythonGone      = "python_gone"
	ProblemPythonMissing   = "python_missing"
	ProblemPythonVersion   = "python_not_313"
	ProblemPythonArch      = "python_not_arm64"
	ProblemPythonUnchecked = "python_unchecked"
	ProblemPackageRecord   = "package_record_missing"
	ProblemPackageTwice    = "package_record_ambiguous"
	ProblemPackageRead     = "package_record_unreadable"
	ProblemPackageMissing  = "package_missing"
	ProblemTorchMissing    = "torch_missing"
	ProblemCUDAMissing     = "cuda_libraries_missing"
)

// versionPattern is what Probe accepts as a version: it is shown to people
// and nothing else is done with it.
var versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+!_-]{0,63}$`)

// machineARM64 is the machine field of a PE file for Arm64.
const machineARM64 = 0xAA64

// Probe looks at one folder and describes the copy of the port in it. It
// reads files only: it starts no process, so it is quick and safe to call
// often. The port's own check is SelfCheck.
//
// The folder is the root of the copy. The ".venv" folder and its "Scripts"
// folder are accepted too, and Probe gives back the root. A folder without
// ".venv\Scripts\vllm.exe" is no copy and gives CodeNotAnInstall.
//
// A copy that cannot run comes back with the health "broken" and a problem for
// each cause. Probe cannot tell more than the files show: it does not run
// Python, so it does not know that the copy starts.
func (a *Adapter) Probe(_ context.Context, dir string) (engine.Installation, error) {
	root, ok := a.findRoot(dir)
	if !ok {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the folder holds no copy of vLLM: it has no %s\\%s\\%s", venvDir, scriptsDir, executable)
	}
	venv := filepath.Join(root, venvDir)
	site := filepath.Join(venv, "Lib", "site-packages")
	inst := engine.Installation{
		Engine:     engine.VLLM,
		Root:       root,
		Executable: filepath.Join(venv, scriptsDir, executable),
		Health:     engine.HealthOK,
	}
	var problems []engine.Problem

	version, ps := a.packageVersion(site)
	inst.Version = version
	problems = append(problems, ps...)
	if _, err := a.files.Stat(filepath.Join(site, "vllm")); err != nil {
		problems = append(problems, engine.Problem{Code: ProblemPackageMissing,
			Message: "The vllm package is missing from the environment. Install the port again."})
	}
	problems = append(problems, a.checkPython(venv)...)
	problems = append(problems, a.checkTorch(site)...)

	if len(problems) > 0 {
		inst.Problems = problems
		inst.Health = engine.HealthBroken
		// A problem that only says what Spork could not tell leaves the copy
		// usable.
		if onlyUnchecked(problems) {
			inst.Health = engine.HealthDegraded
		}
	}
	return inst, nil
}

// onlyUnchecked reports whether every problem is one of "could not tell".
func onlyUnchecked(problems []engine.Problem) bool {
	for _, p := range problems {
		if p.Code != ProblemPythonUnchecked {
			return false
		}
	}
	return true
}

// findRoot returns the root of the copy that dir names or lies in.
func (a *Adapter) findRoot(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	abs = filepath.Clean(abs)
	candidates := []string{abs}
	if strings.EqualFold(filepath.Base(abs), scriptsDir) && strings.EqualFold(filepath.Base(filepath.Dir(abs)), venvDir) {
		candidates = append(candidates, filepath.Dir(filepath.Dir(abs)))
	}
	if strings.EqualFold(filepath.Base(abs), venvDir) {
		candidates = append(candidates, filepath.Dir(abs))
	}
	for _, root := range candidates {
		info, err := a.files.Stat(filepath.Join(root, venvDir, scriptsDir, executable))
		if err == nil && info.Mode().IsRegular() {
			return root, true
		}
	}
	return "", false
}

// packageVersion reads the version of the vllm package from its record: the
// one folder "vllm-<version>.dist-info" and the Version line of its METADATA.
func (a *Adapter) packageVersion(site string) (string, []engine.Problem) {
	records, err := a.recordFolders(site)
	if err != nil {
		return "", []engine.Problem{{Code: ProblemPackageRecord, Message: "The environment has no package folder (Lib\\site-packages). Make the environment again."}}
	}
	switch len(records) {
	case 0:
		return "", []engine.Problem{{Code: ProblemPackageRecord, Message: "The environment holds no record of the vllm package. Install the port again."}}
	case 1:
	default:
		return "", []engine.Problem{{Code: ProblemPackageTwice, Message: "The environment holds more than one record of the vllm package. Make the environment again."}}
	}
	data, err := a.files.ReadFile(filepath.Join(site, records[0], metadataFile))
	if err != nil {
		return "", []engine.Problem{{Code: ProblemPackageRead, Message: "The record of the vllm package cannot be read. Install the port again."}}
	}
	version := metadataVersion(data)
	if !versionPattern.MatchString(version) {
		return "", []engine.Problem{{Code: ProblemPackageRead, Message: "The record of the vllm package holds no usable version. Install the port again."}}
	}
	return version, nil
}

// recordFolders returns the names of the record folders of the vllm package in
// site: the folders "vllm-<version>.dist-info". The error is the error of the
// read of site.
func (a *Adapter) recordFolders(site string) ([]string, error) {
	entries, err := a.files.ReadDir(site)
	if err != nil {
		return nil, err
	}
	var records []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && strings.HasPrefix(strings.ToLower(name), distPrefix) && strings.HasSuffix(strings.ToLower(name), distSuffix) {
			records = append(records, name)
		}
	}
	return records, nil
}

// metadataVersion returns the Version of a METADATA file. The headers end at
// the first empty line.
func metadataVersion(data []byte) string {
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			return ""
		}
		if v, ok := strings.CutPrefix(line, "Version:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// checkPython looks at the Python of the environment: the folder that it was
// made from, its version and its processor.
func (a *Adapter) checkPython(venv string) []engine.Problem {
	var out []engine.Problem
	python := filepath.Join(venv, scriptsDir, pythonExe)
	if info, err := a.files.Stat(python); err != nil || !info.Mode().IsRegular() {
		out = append(out, engine.Problem{Code: ProblemPythonMissing,
			Message: "The environment has no Scripts\\python.exe. Make the environment again."})
	}
	cfg, err := a.files.ReadFile(filepath.Join(venv, venvConfig))
	if err != nil {
		return append(out, engine.Problem{Code: ProblemVenvConfig,
			Message: "The environment has no readable pyvenv.cfg, so Spork cannot tell which Python it was made from. Make the environment again."})
	}
	values := parseVenvConfig(cfg)
	home := values["home"]
	if home == "" {
		out = append(out, engine.Problem{Code: ProblemVenvConfig,
			Message: "The pyvenv.cfg of the environment names no home folder, so Spork cannot tell which Python it was made from. Make the environment again."})
	} else if info, err := a.files.Stat(home); err != nil || !info.IsDir() {
		out = append(out, engine.Problem{Code: ProblemPythonGone,
			Message: "The Python that this environment was made from is gone: the home folder in pyvenv.cfg does not exist. Install Python 3.13 for Arm64 again, or make the environment again."})
	}

	version := values["version"]
	if version == "" {
		version = values["version_info"]
	}
	unchecked := ""
	switch {
	case version == "":
		unchecked = "its version"
	case !strings.HasPrefix(version, "3.13.") && version != "3.13":
		out = append(out, engine.Problem{Code: ProblemPythonVersion,
			Message: "The environment was made with a Python that is not 3.13, and the port is built for 3.13 only. Make the environment again with Python 3.13 for Arm64."})
	}
	head, err := a.files.ReadHead(python, 4096)
	machine, ok := peMachine(head)
	switch {
	case err != nil || !ok:
		if unchecked != "" {
			unchecked += " and "
		}
		unchecked += "its processor"
	case machine != machineARM64:
		out = append(out, engine.Problem{Code: ProblemPythonArch,
			Message: "The Python of the environment is not built for Arm64, and the port is. Make the environment again with Python 3.13 for Arm64."})
	}
	if unchecked != "" {
		out = append(out, engine.Problem{Code: ProblemPythonUnchecked,
			Message: "Spork could not tell " + unchecked + " for the Python of this environment without running it, and it does not run it. Run the check of the port to be sure."})
	}
	return out
}

// parseVenvConfig reads the "key = value" lines of a pyvenv.cfg. The keys are
// in lower case.
func parseVenvConfig(data []byte) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(string(data)) {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if _, seen := out[key]; !seen {
			out[key] = strings.TrimSpace(v)
		}
	}
	return out
}

// peMachine returns the machine field of a PE file from its first bytes.
func peMachine(head []byte) (uint16, bool) {
	if len(head) < 64 || !bytes.HasPrefix(head, []byte("MZ")) {
		return 0, false
	}
	off := int(binary.LittleEndian.Uint32(head[60:64]))
	if off < 0 || off+6 > len(head) || !bytes.Equal(head[off:off+4], []byte("PE\x00\x00")) {
		return 0, false
	}
	return binary.LittleEndian.Uint16(head[off+4 : off+6]), true
}

// cudaLibraries are the families of CUDA libraries that torch ships and that
// the engine needs. The number in a name changes with the CUDA version, so
// the files are matched by pattern.
func cudaLibraries() []string { return []string{"cudart64_*.dll", "cublas64_*.dll"} }

// checkTorch looks for torch and its CUDA libraries.
func (a *Adapter) checkTorch(site string) []engine.Problem {
	torch := filepath.Join(site, "torch")
	if info, err := a.files.Stat(torch); err != nil || !info.IsDir() {
		return []engine.Problem{{Code: ProblemTorchMissing, Message: "The torch package is missing from the environment. Install the port again."}}
	}
	entries, err := a.files.ReadDir(filepath.Join(torch, "lib"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return []engine.Problem{{Code: ProblemCUDAMissing, Message: "The library folder of torch cannot be read. Install the port again."}}
	}
	var missing []string
	for _, pattern := range cudaLibraries() {
		found := false
		for _, e := range entries {
			if ok, _ := path.Match(pattern, strings.ToLower(e.Name())); ok && !e.IsDir() {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, strings.SplitN(pattern, "64_", 2)[0])
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return []engine.Problem{{Code: ProblemCUDAMissing,
		Message: "The CUDA libraries of torch are missing (" + strings.Join(missing, ", ") + "). Install the port again."}}
}
