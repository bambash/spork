package doctor

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// maxEvidenceProblems is the most problems that one engine check lists.
const maxEvidenceProblems = 5

// dllPattern finds the names of library files in a problem message.
var dllPattern = regexp.MustCompile(`(?i)[\w*.-]+\.dll`)

// fixedTextCode reports whether the adapters write the message of the code as
// fixed text, with no folder and no program output in it. Only these messages
// reach the report. A code that is not listed here shows its code alone. The
// probe of each engine decides the list: the vLLM self-check messages hold the
// name and the output of a check, and a record error holds a path, so those
// codes are left out.
func fixedTextCode(code string) bool {
	switch code {
	case
		// Basalt.
		"engine_not_running", "engine_no_answer", "engine_exit_error", "engine_version_unreadable",
		"python_env_missing", "library_missing", "vision_sidecar_missing",
		// llama.cpp.
		"server_library_missing", "not_runnable", "no_answer", "version_unreadable",
		"cuda_backend_missing", "cuda_runtime_missing",
		// vLLM.
		"venv_config_unreadable", "python_gone", "python_missing", "python_not_313",
		"python_not_arm64", "python_unchecked", "package_record_missing",
		"package_record_ambiguous", "package_record_unreadable", "package_missing",
		"torch_missing", "cuda_libraries_missing", "self_check_unreadable":
		return true
	}
	return false
}

// problemDetail returns the message of a problem that the report may show, or
// an empty text for a code whose message is not fixed text.
func problemDetail(p engine.Problem) string {
	if fixedTextCode(p.Code) {
		return p.Message
	}
	return ""
}

// engineChecks returns one check per engine of src, the primary engine
// first. A nil source gives no checks.
func engineChecks(src *EngineSource) []Check {
	if src == nil {
		return nil
	}
	checks := make([]Check, 0, len(src.Engines))
	for i, ref := range src.Engines {
		checks = append(checks, engineCheck(src, ref, i == 0))
	}
	return checks
}

// engineCheck checks the copies of one engine that Spork recorded.
func engineCheck(src *EngineSource, ref EngineRef, primary bool) Check {
	return Check{
		ID: "engine." + string(ref.ID), Title: "The " + ref.Name + " engine", Group: GroupEngines,
		Run: func(ctx context.Context) Result {
			return engineResult(ctx, src, ref, primary)
		},
	}
}

// engineRecords are the recorded copies of one engine.
type engineRecords struct {
	ref     EngineRef
	records []enginemgr.Record
	saved   string
}

// readEngines reads the copies of every engine of src.
func readEngines(ctx context.Context, src *EngineSource) ([]engineRecords, error) {
	if src.Copies == nil {
		return nil, fmt.Errorf("the engine source has no reader of the copies")
	}
	out := make([]engineRecords, 0, len(src.Engines))
	for _, ref := range src.Engines {
		records, saved, err := src.Copies(ctx, ref.ID)
		if err != nil {
			return nil, fmt.Errorf("read the copies of %s: %w", ref.ID, err)
		}
		out = append(out, engineRecords{ref: ref, records: records, saved: saved})
	}
	return out, nil
}

// engineResult gives the state of one engine. The first state that holds
// wins.
func engineResult(ctx context.Context, src *EngineSource, ref EngineRef, primary bool) Result {
	all, err := readEngines(ctx, src)
	if err != nil {
		return Result{Status: apitypes.DoctorWarn, Summary: "Spork could not read the record of the engine copies.",
			Explanation: "Run the doctor again in a moment."}
	}
	mine := engineRecords{ref: ref}
	anyRuns, total := false, 0
	for _, e := range all {
		total += len(e.records)
		for _, r := range e.records {
			anyRuns = anyRuns || canRun(r.Health)
		}
		if e.ref.ID == ref.ID {
			mine = e
		}
	}
	if len(mine.records) == 0 {
		return noCopyResult(ref, primary, anyRuns, total)
	}
	start, _ := startCopy(mine.records, mine.saved)
	return copyResult(ref, start, mine.records)
}

// noCopyResult gives the state of an engine with no recorded copy.
func noCopyResult(ref EngineRef, primary, anyRuns bool, total int) Result {
	installed := []apitypes.DoctorEvidence{{Label: "installed", Value: "no"}}
	if !primary || anyRuns {
		return Result{Status: apitypes.DoctorOK, Summary: ref.Name + " is not installed.", Evidence: installed}
	}
	const explanation = "Spork needs an engine to serve a model. Open the Engines page and install %s."
	if total == 0 {
		return Result{Status: apitypes.DoctorWarn, Summary: "No engine is installed.",
			Explanation: fmt.Sprintf(explanation, ref.Name), Evidence: installed}
	}
	return Result{Status: apitypes.DoctorWarn, Summary: "No engine can run.",
		Explanation: fmt.Sprintf(explanation, ref.Name), Evidence: installed}
}

// copyResult gives the state of an engine whose copy is start, the copy that
// a start uses.
func copyResult(ref EngineRef, start enginemgr.Record, all []enginemgr.Record) Result {
	name := versioned(ref.Name, start.Version)
	evidence := engineEvidence(start, all)
	var r Result
	switch {
	case !canRun(start.Health):
		r = cannotRunResult(ref, start, name, evidence)
	case start.Health == engine.HealthDegraded:
		explanation := "Open the Engines page to see the problem."
		if detail := firstDetail(start.Problems); detail != "" {
			explanation = detail
		}
		r = Result{Status: apitypes.DoctorInfo, Summary: name + " can run, with a problem.",
			Explanation: explanation, Evidence: evidence}
	default:
		r = Result{Status: apitypes.DoctorOK, Summary: name + " can run.", Evidence: evidence}
	}
	// cuda_runtime_missing is a degraded problem of llama.cpp, so the note
	// applies to either state.
	if ref.ID == engine.LlamaCpp && hasProblem(start.Problems, "cuda_runtime_missing") {
		r.FieldNote = "FN-50"
	}
	return r
}

// cannotRunResult gives the state of a copy that cannot run.
func cannotRunResult(ref EngineRef, start enginemgr.Record, name string, evidence []apitypes.DoctorEvidence) Result {
	explanation := "Open the Engines page and install " + ref.Name + " again."
	r := Result{Status: apitypes.DoctorWarn, Evidence: evidence}
	if libs := missingLibraries(start.Problems); len(libs) > 0 {
		r.Summary = name + " cannot run: " + joinNames(libs) + " " + isAre(len(libs)) + " missing."
		r.Explanation = explanation + " The install puts the missing libraries beside the program."
		if ref.ID == engine.Basalt {
			r.FieldNote = "FN-32"
		}
	} else {
		r.Summary = name + " cannot run."
		r.Explanation = explanation
	}
	return r
}

// engineEvidence lists the values of the copy that a start uses. It holds no
// folder and no program path.
func engineEvidence(start enginemgr.Record, all []enginemgr.Record) []apitypes.DoctorEvidence {
	installed := "yes, added by you"
	if start.Managed != nil {
		installed = "yes, by Spork"
	}
	version := start.Version
	if version == "" {
		version = "not read"
	}
	ev := []apitypes.DoctorEvidence{
		{Label: "installed", Value: installed},
		{Label: "version", Value: version},
		{Label: "health", Value: string(start.Health)},
	}
	if len(all) > 1 {
		ev = append(ev, apitypes.DoctorEvidence{Label: "copies", Value: fmt.Sprintf("%d, %d can run", len(all), countRunnable(all))})
	}
	for i, p := range start.Problems {
		if i == maxEvidenceProblems {
			break
		}
		value := p.Code
		if detail := problemDetail(p); detail != "" {
			value += ": " + detail
		}
		ev = append(ev, apitypes.DoctorEvidence{Label: "problem", Value: value})
	}
	if libs := missingLibraries(start.Problems); len(libs) > 0 {
		ev = append(ev, apitypes.DoctorEvidence{Label: "missing library", Value: strings.Join(libs, ", ")})
	}
	if m := start.Managed; m != nil && m.Check != "" {
		ev = append(ev, apitypes.DoctorEvidence{Label: "engine check at install", Value: installCheckText(*m)})
	}
	probe := "not known"
	if !start.Checked.IsZero() {
		probe = start.Checked.UTC().Format(time.RFC3339)
	}
	return append(ev, apitypes.DoctorEvidence{Label: "last probe", Value: probe})
}

// installCheckText says what the engine's own check at the install gave.
func installCheckText(m enginemgr.Managed) string {
	switch m.Check {
	case "passed":
		if m.CheckAt.IsZero() {
			return "passed"
		}
		return "passed on " + m.CheckAt.UTC().Format("2006-01-02")
	case "not_run":
		return "not run"
	}
	return "not known"
}

// startCopy returns the copy that a start uses: the saved default when it can
// run, else the first copy that can run, else the first copy. It returns false
// when records is empty. The daemon has the same rule in startCopyID, and a
// test in each package pins it.
func startCopy(records []enginemgr.Record, saved string) (enginemgr.Record, bool) {
	if saved != "" {
		for _, r := range records {
			if r.ID == saved && canRun(r.Health) {
				return r, true
			}
		}
	}
	for _, r := range records {
		if canRun(r.Health) {
			return r, true
		}
	}
	if len(records) > 0 {
		return records[0], true
	}
	return enginemgr.Record{}, false
}

// canRun reports whether a copy with the health can run.
func canRun(h engine.Health) bool {
	return h == engine.HealthOK || h == engine.HealthDegraded
}

// countRunnable counts the copies that can run.
func countRunnable(records []enginemgr.Record) int {
	n := 0
	for _, r := range records {
		if canRun(r.Health) {
			n++
		}
	}
	return n
}

// missingLibraries returns the names of the library files that the problems
// name, each once, in the order of the problems. Only the messages of fixed
// text are read.
func missingLibraries(problems []engine.Problem) []string {
	var out []string
	for _, p := range problems {
		detail := problemDetail(p)
		if detail == "" {
			continue
		}
		for _, name := range dllPattern.FindAllString(detail, -1) {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// firstDetail returns the fixed text of the first problem that has one, or an
// empty text.
func firstDetail(problems []engine.Problem) string {
	for _, p := range problems {
		if d := problemDetail(p); d != "" {
			return d
		}
	}
	return ""
}

// hasProblem reports whether a problem has the code.
func hasProblem(problems []engine.Problem, code string) bool {
	for _, p := range problems {
		if p.Code == code {
			return true
		}
	}
	return false
}

// versioned returns the name with the version, or the name alone without a
// version.
func versioned(name, version string) string {
	if version == "" {
		return name
	}
	return name + " " + version
}

// joinNames joins names as a list in words: "a", "a and b", "a, b and c".
func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// isAre returns the verb for n names.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}
