package daemon

import (
	"log/slog"
	"path/filepath"
	"slices"

	"spork/internal/config"
	"spork/internal/engine"
	"spork/internal/engine/basalt"
	"spork/internal/engine/llamacpp"
	"spork/internal/engine/vllm"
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
// at the first start of a model of its engine, and at a list of the engines
// (foundInstalls.listCopy).
func newMachineSources(cfg config.Config, log *slog.Logger, getenv func(string) string) *machineSources {
	return newMachineSourcesWith(machineDeps{
		engines: []engine.Engine{
			basalt.New(basalt.Options{Logger: log}),
			llamacpp.New(llamacpp.Deps{Logger: log}),
			vllm.New(vllm.Options{Logger: log}),
		},
		engineDirs: cfg.Engines.Dirs,
		modelDirs:  modelFolders(cfg.Models),
		getenv:     getenv,
		log:        log,
	})
}

// newMachineSourcesWith builds the sources. It reads nothing from the disk:
// the copies are found at the first start, and the folders are scanned at
// each list.
func newMachineSourcesWith(d machineDeps) *machineSources {
	return &machineSources{
		engines:  slices.Clone(d.engines),
		installs: newFoundInstalls(d.engines, d.engineDirs, d.getenv, d.log),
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
