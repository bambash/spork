package daemon

import (
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
)

// machineSources are the engines, the engine copies and the models of a
// daemon outside demo mode: the copies of the engines and the models that
// are already on the machine. Each model has one engine: a pack goes to
// Basalt, a GGUF file to llama.cpp, and a checkpoint folder to vLLM.
type machineSources struct {
	engines  []engine.Engine
	installs *foundInstalls
	models   *modelLibrary
}

// machineDeps is what newMachineSourcesWith needs. Tests pass fakes.
type machineDeps struct {
	// engines are the adapters of the engines that the daemon can start.
	engines []engine.Engine
	// engineDirs are the folders of engines.dirs.
	engineDirs []string
	// recordsFile is the record file of the engine copies. Empty keeps the
	// record in memory only.
	recordsFile string
	// optionsFile is the file of the saved options of the copies. Empty keeps
	// them in memory only. program is programID of this Spork program.
	optionsFile string
	program     string
	// modelDirs are the model folders to scan.
	modelDirs []string
	// getenv returns an environment variable, as os.Getenv does. An adapter
	// reads the search path through it.
	getenv func(string) string
	log    *slog.Logger
}

// newMachineSources returns the sources of the settings: the adapters of
// Basalt, llama.cpp and vLLM, the folders of engines.dirs, and the folders of
// models.dir and models.extra_dirs. An adapter runs a program of a copy only
// at the first start of a model of its engine, at the first list of the
// engines for a folder that the record of the engine copies does not hold
// (foundInstalls.listCopies), at the adoption of a folder, and at a check on
// demand. optionsFile and program are passed to machineDeps.
func newMachineSources(cfg config.Config, recordsFile, optionsFile, program string, log *slog.Logger, getenv func(string) string) *machineSources {
	return newMachineSourcesWith(machineDeps{
		engines: []engine.Engine{
			basalt.New(basalt.Options{Logger: log, CublasDir: cfg.Engines.CublasDir}),
			llamacpp.New(llamacpp.Deps{Logger: log}),
			vllm.New(vllm.Options{Logger: log}),
		},
		engineDirs:  cfg.Engines.Dirs,
		recordsFile: recordsFile,
		optionsFile: optionsFile,
		program:     program,
		modelDirs:   modelFolders(cfg.Models),
		getenv:      getenv,
		log:         log,
	})
}

// newMachineSourcesWith builds the sources. It reads the record file of the
// engine copies and runs nothing: the copies are found at the first start,
// and the folders are scanned at each list.
func newMachineSourcesWith(d machineDeps) *machineSources {
	installs := newFoundInstallsWith(d.engines, d.engineDirs, d.getenv, d.log, d.recordsFile)
	installs.optionsFile = d.optionsFile
	installs.program = d.program
	return &machineSources{
		engines:  slices.Clone(d.engines),
		installs: installs,
		models:   newModelLibrary(d.modelDirs, d.log),
	}
}

// modelFolders returns the model folders of the settings: models.dir first,
// then models.extra_dirs, cleaned and without repeats.
func modelFolders(m config.Models) []string {
	return cleanFolders(append([]string{m.Dir}, m.ExtraDirs...))
}

// cleanFolders returns the folders that are full paths, cleaned, in order and
// without repeats. An empty or relative entry is left out: Validate refuses
// one, so only a caller that skipped Validate can pass it.
func cleanFolders(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}
