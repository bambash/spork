package fake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/version"
)

// MarkerName is the name of the file that makes a folder a copy of the fake
// engine.
const MarkerName = "fake-engine.json"

// ChannelBuiltIn is the channel of the fake engine that is part of the
// Spork program.
const ChannelBuiltIn = "builtin"

// maxMarkerBytes limits the marker file that Probe reads.
const maxMarkerBytes = 64 << 10

// The codes of the problems that Probe finds itself.
const (
	problemMarkerUnreadable = "marker_unreadable"
	problemMarkerInvalid    = "marker_invalid"
	problemVersionMissing   = "version_missing"
	problemProgramUnknown   = "program_unknown"
	problemUnnamed          = "problem_unnamed"
)

// Marker is the content of the marker file. It describes a pretend copy of
// the fake engine, so a demo and a test can show copies in every state of
// health. The fake engine has no files of its own: every copy runs the
// Spork program.
type Marker struct {
	// Version is the version that the copy claims.
	Version string `json:"version"`
	// Channel names the pretend source of the copy.
	Channel string `json:"channel,omitempty"`
	// Health is the health that the copy claims. Empty means that the health
	// follows from the problems.
	Health engine.Health `json:"health,omitempty"`
	// Problems are the problems that the copy claims.
	Problems []engine.Problem `json:"problems,omitempty"`
}

// WriteInstall makes dir a copy of the fake engine: it creates the folder
// and writes the marker file.
func WriteInstall(dir string, marker Marker) error {
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return fmt.Errorf("write the marker of a fake engine: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the folder of a fake engine: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, MarkerName), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write the marker of a fake engine: %w", err)
	}
	return nil
}

// BuiltIn returns the fake engine that is part of the Spork program. It
// needs no folder and no marker.
func (a *Adapter) BuiltIn() engine.Installation {
	inst := engine.Installation{
		Engine:     engine.Fake,
		Version:    version.Version,
		Executable: a.executable,
		Channel:    ChannelBuiltIn,
	}
	if a.executable != "" {
		inst.Root = filepath.Dir(a.executable)
	}
	return a.checked(inst, engine.HealthOK)
}

// Probe describes the copy of the fake engine in a folder. A folder is a
// copy when it holds the marker file.
func (a *Adapter) Probe(_ context.Context, dir string) (engine.Installation, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the folder is not a copy of the fake engine: its path cannot be read")
	}
	// The answer for a path that is not a folder must not depend on the
	// system: the systems name that error in different ways.
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the path is not a copy of the fake engine: it is not a folder that Spork can read")
	}
	marker, problem, found := loadMarker(filepath.Join(root, MarkerName))
	if !found {
		return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "",
			"the folder is not a copy of the fake engine: it has no file %s", MarkerName)
	}
	inst := engine.Installation{Engine: engine.Fake, Root: root, Executable: a.executable}
	if problem != nil {
		// The folder is a copy, and the copy cannot be used.
		inst.Problems = []engine.Problem{*problem}
		return a.checked(inst, engine.HealthBroken), nil
	}
	inst.Version = strings.TrimSpace(marker.Version)
	inst.Channel = strings.TrimSpace(marker.Channel)
	inst.Problems = marker.Problems
	return a.checked(inst, marker.Health), nil
}

// loadMarker reads the marker file of a copy. found is false when the
// folder has no marker file. A marker file that cannot be read or
// understood is a problem of the copy, and comes back as one.
func loadMarker(path string) (marker Marker, problem *engine.Problem, found bool) {
	data, err := readLimited(path, maxMarkerBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Marker{}, nil, false
	case err != nil:
		return Marker{}, &engine.Problem{Code: problemMarkerUnreadable,
			Message: "The file " + MarkerName + " cannot be read. Check the permissions of the folder."}, true
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return Marker{}, &engine.Problem{Code: problemMarkerInvalid,
			Message: "The file " + MarkerName + " is not the JSON that Spork expects. Write it again."}, true
	}
	return marker, nil, true
}

// readLimited reads a file. A file that is longer than limit is an error.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("the file is too long")
	}
	return data, nil
}

// checked makes the health of an installation agree with its problems: a
// healthy copy has a version, a program and no problem, and any other copy
// names at least one problem. claimed is the health that the copy claims.
func (a *Adapter) checked(inst engine.Installation, claimed engine.Health) engine.Installation {
	problems := make([]engine.Problem, 0, len(inst.Problems))
	for _, p := range inst.Problems {
		p.Code, p.Message = strings.TrimSpace(p.Code), strings.TrimSpace(p.Message)
		if p.Code == "" {
			p.Code = problemUnnamed
		}
		if p.Message == "" {
			p.Message = "The copy reports a problem and does not say what it is."
		}
		problems = append(problems, p)
	}
	health := claimed
	switch claimed {
	case engine.HealthOK, engine.HealthDegraded, engine.HealthBroken:
	case "":
		health = engine.HealthOK
	default:
		health = engine.HealthBroken
		problems = append(problems, engine.Problem{Code: problemMarkerInvalid,
			Message: "The file " + MarkerName + " names a health that Spork does not know."})
	}
	broken := func(code, message string) {
		health = engine.HealthBroken
		problems = append(problems, engine.Problem{Code: code, Message: message})
	}
	if inst.Version == "" && !hasProblem(problems, problemMarkerUnreadable, problemMarkerInvalid) {
		broken(problemVersionMissing, "The copy does not say which version it is.")
	}
	if inst.Executable == "" {
		broken(problemProgramUnknown, "Spork cannot find its own program, which holds the fake engine.")
	}
	switch {
	case health == engine.HealthOK && len(problems) > 0:
		health = engine.HealthDegraded
	case health != engine.HealthOK && len(problems) == 0:
		problems = append(problems, engine.Problem{Code: problemUnnamed,
			Message: "The copy reports this health and names no problem."})
	}
	inst.Health = health
	inst.Problems = nil
	if len(problems) > 0 {
		inst.Problems = problems
	}
	return inst
}

func hasProblem(problems []engine.Problem, codes ...string) bool {
	for _, p := range problems {
		for _, code := range codes {
			if p.Code == code {
				return true
			}
		}
	}
	return false
}
