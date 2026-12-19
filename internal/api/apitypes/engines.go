package apitypes

// Engine is one engine that this daemon knows, with the copy of it that
// Spork found.
type Engine struct {
	// ID names the engine, such as "basalt". Model.Engine holds the same ID.
	ID string `json:"id"`
	// Name is the name that people read, such as "llama.cpp".
	Name string `json:"name"`
	// Formats are the model formats that the engine serves, such as "gguf".
	Formats []string `json:"formats"`
	// State is EngineStateWorking, EngineStateFailed or EngineStateNotFound.
	State string `json:"state"`
	// Folder is the folder of the copy. It is empty when Spork found no copy.
	Folder string `json:"folder"`
	// Program is the program of the copy that a start runs. It is empty when
	// Spork found no copy, or when the probe could not tell.
	Program string `json:"program"`
	// Version is the version as the copy reports it. It is empty when the
	// probe could not read it.
	Version string `json:"version"`
	// Problem says in plain words what is wrong with the copy and what to
	// do. It is empty for a copy without a problem.
	Problem string `json:"problem"`
}

// The states of the copy of an engine.
const (
	// EngineStateWorking: Spork found a copy, and the probe says that it
	// can run. Problem may still hold something worth showing.
	EngineStateWorking = "working"
	// EngineStateFailed: Spork found a copy, and the probe says that it
	// cannot run. Problem says why.
	EngineStateFailed = "failed"
	// EngineStateNotFound: no engine folder holds a copy of the engine.
	EngineStateNotFound = "not_found"
)

// EnginesResponse is the answer of GET /api/v1/engines. Each read probes the
// engine folders again.
type EnginesResponse struct {
	// Engines are the engines that this daemon knows, the primary engine
	// first.
	Engines []Engine `json:"engines"`
}

// EngineFolders is the answer of GET and PUT /api/v1/settings/engines:
// engines.dirs as the config file holds it.
type EngineFolders struct {
	// Dirs are the folders that hold a copy of an engine that Spork did not
	// install: the install folder of a copy, or its bin folder.
	Dirs []string `json:"dirs"`
}

// EngineFoldersRequest is the body of PUT /api/v1/settings/engines. It holds
// the whole list: a folder that it leaves out is removed. The next start of
// a model and the next list of the engines use the new folders. The codes
// of a refusal are CodeFolderNotFound, CodeFolderRepeated and the codes of
// the config rules for a folder.
type EngineFoldersRequest struct {
	// Dirs are the engine folders as full paths.
	Dirs []string `json:"dirs"`
}

// EngineFoldersFieldDirs is the value of the detail "field" of an error of
// PUT /api/v1/settings/engines that is about a folder.
const EngineFoldersFieldDirs = "dirs"
