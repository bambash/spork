package apitypes

import "time"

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
	// Installations are the copies of the engine that Spork knows, in the
	// order of the engine folders. The fields above describe one of them,
	// or the copy that a start found on the search path.
	Installations []EngineInstallation `json:"installations"`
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

// EnginesResponse is the answer of GET /api/v1/engines. A read probes only a
// folder of the engine folders that Spork has no record of yet. The check of
// a copy probes it again.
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
// a model and the next list of the engines use the new folders. The daemon
// probes each new folder with every engine. The codes of a refusal are
// CodeFolderNotFound, CodeFolderRepeated, CodeNotAnEngine and the codes of
// the config rules for a folder.
type EngineFoldersRequest struct {
	// Dirs are the engine folders as full paths.
	Dirs []string `json:"dirs" openapi:"optional"`
}

// EngineFoldersFieldDirs is the value of the detail "field" of an error of
// PUT /api/v1/settings/engines that is about a folder.
const EngineFoldersFieldDirs = "dirs"

// EngineInstallation is one copy of an engine that Spork knows.
type EngineInstallation struct {
	// ID names the copy in the routes of the engine copies.
	ID string `json:"id"`
	// Folder is the engine folder that holds the copy: an entry of
	// engines.dirs.
	Folder string `json:"folder"`
	// Program is the program that the last check found. It is empty when
	// the check could not tell.
	Program string `json:"program"`
	// Version is the version as the copy reported it at the last check. It
	// is empty when the check could not read it.
	Version string `json:"version"`
	// Adopted is true for a copy that the user pointed Spork at. Spork never
	// changes or deletes an adopted copy. It is false for a copy that Spork
	// installed into its engines folder: removing such a copy deletes its
	// folder.
	Adopted bool `json:"adopted"`
	// Health is EngineHealthOK, EngineHealthDegraded or EngineHealthBroken.
	Health string `json:"health"`
	// Problems are what the last check found wrong, the ones that stop the
	// copy first.
	Problems []EngineProblem `json:"problems"`
	// Default is true for the default copy of its engine: a start of a model
	// of the engine tries it first. When no copy can run, it is the first
	// copy, so a default copy can be one that cannot run.
	Default bool `json:"default"`
	// AddedAt is when Spork first recorded the copy, or null when not known.
	AddedAt *time.Time `json:"added_at"`
	// CheckedAt is when Spork last probed the copy, or null when not known.
	CheckedAt *time.Time `json:"checked_at"`
}

// EngineProblem is one thing that is wrong with a copy of an engine.
type EngineProblem struct {
	// Code is stable and machine readable, such as "library_missing".
	Code string `json:"code"`
	// Message says what is wrong and what to do, in plain words.
	Message string `json:"message"`
}

// The health of a copy of an engine.
const (
	// EngineHealthOK: the copy can run.
	EngineHealthOK = "ok"
	// EngineHealthDegraded: the copy can run and has a problem worth showing.
	EngineHealthDegraded = "degraded"
	// EngineHealthBroken: the copy cannot run until a problem is fixed.
	EngineHealthBroken = "broken"
)

// EngineDefaultRequest is the body of POST /api/v1/engines/{engine}/default.
type EngineDefaultRequest struct {
	// ID is the ID of the copy that becomes the default.
	ID string `json:"id"`
}

// The codes of the routes of the engine copies.
const (
	// CodeEngineCopyNotFound: the engine has no copy with the ID in an
	// engine folder. The status is 404.
	CodeEngineCopyNotFound = "engine_copy_not_found"
	// CodeEngineCopyBroken: the copy cannot run, so it cannot be the
	// default. The status is 409.
	CodeEngineCopyBroken = "engine_copy_broken"
	// CodeEngineCopyInUse: an instance runs the copy, or another copy in the
	// same folder. The status is 409.
	CodeEngineCopyInUse = "engine_copy_in_use"
	// CodeNotAnEngine: PUT /api/v1/settings/engines adds a folder in which
	// no engine finds a copy. The status is 400, and the detail names the
	// field "dirs".
	CodeNotAnEngine = "not_an_engine"
)
