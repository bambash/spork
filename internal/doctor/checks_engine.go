package doctor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/machine"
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
// first. A nil source gives no checks. profile is the machine profile of the
// run; the driver is read from it.
func engineChecks(src *EngineSource, profile *profileSource) []Check {
	return engineChecksOn(src, profile, enginemgr.Platform())
}

// engineChecksOn returns the checks of engineChecks for the platform, in the
// form that enginemgr.Platform returns.
func engineChecksOn(src *EngineSource, profile *profileSource, platform string) []Check {
	if src == nil {
		return nil
	}
	checks := make([]Check, 0, len(src.Engines))
	for i, ref := range src.Engines {
		checks = append(checks, engineCheck(src, ref, i == 0, installsEngine(ref.ID, platform), profile))
	}
	return checks
}

// installsEngine reports whether Spork installs the engine on the platform.
// The channel of the engine decides, as it does for the installer. The answer
// needs no adapter, so the channels get none. Any other engine, such as
// Basalt, covers every platform.
func installsEngine(id engine.ID, platform string) bool {
	var ch enginemgr.Channel
	switch id {
	case engine.LlamaCpp:
		ch = enginemgr.NewLlamaCppChannel(nil)
	case engine.VLLM:
		ch = enginemgr.NewVLLMChannel(nil)
	default:
		return true
	}
	pc, ok := ch.(enginemgr.PlatformChannel)
	return !ok || pc.CoversPlatform(platform)
}

// engineCheck checks the copies of one engine that Spork recorded. installs
// says whether Spork installs the engine on this system.
func engineCheck(src *EngineSource, ref EngineRef, primary, installs bool, profile *profileSource) Check {
	return Check{
		ID: "engine." + string(ref.ID), Title: "The " + ref.Name + " engine", Group: GroupEngines,
		Run: func(ctx context.Context) Result {
			return engineResult(ctx, src, ref, primary, installs, profile)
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
func engineResult(ctx context.Context, src *EngineSource, ref EngineRef, primary, installs bool, profile *profileSource) Result {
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
	return copyResult(ctx, src, ref, start, mine.records, installs, profile)
}

// noCopyResult gives the state of an engine with no recorded copy.
func noCopyResult(ref EngineRef, primary, anyRuns bool, total int) Result {
	installed := []apitypes.DoctorEvidence{{Label: "installed", Value: "no"}}
	if !primary || anyRuns {
		return Result{Status: apitypes.DoctorOK, Summary: ref.Name + " is not installed.", Evidence: installed}
	}
	const explanation = "Spork needs an engine to serve a model. Open the Engines tab of the Models page and install %s."
	if total == 0 {
		return Result{Status: apitypes.DoctorWarn, Summary: "No engine is installed.",
			Explanation: fmt.Sprintf(explanation, ref.Name), Evidence: installed}
	}
	return Result{Status: apitypes.DoctorWarn, Summary: "No engine can run.",
		Explanation: fmt.Sprintf(explanation, ref.Name), Evidence: installed}
}

// copyResult gives the state of an engine whose copy is start, the copy that
// a start uses. The driver and the update are read for the copy and shown as
// evidence. An old driver takes the place of the other states of a copy that
// can run. Where Spork does not install the engine, the text of a problem is
// left out, because it can say to install the copy again.
func copyResult(ctx context.Context, src *EngineSource, ref EngineRef, start enginemgr.Record, all []enginemgr.Record, installs bool, profile *profileSource) Result {
	name := versioned(ref.Name, start.Version)
	evidence := engineEvidence(start, all, installs)
	drv := readDriver(ctx, profile, ref.ID)
	evidence = append(evidence, apitypes.DoctorEvidence{Label: "driver", Value: drv.value})
	evidence = append(evidence, drv.kept...)
	var latest string
	if start.Health == engine.HealthOK {
		var note string
		note, latest = updateState(readReleases(ctx, src, ref.ID))
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "update", Value: note})
	}
	var r Result
	switch {
	case !canRun(start.Health):
		r = cannotRunResult(ref, start, name, installs, evidence)
	case start.Health == engine.HealthDegraded:
		explanation := "Open the Engines tab of the Models page to see the problem."
		if detail := firstDetail(start.Problems); installs && detail != "" {
			explanation = detail
		}
		r = Result{Status: apitypes.DoctorInfo, Summary: name + " can run, with a problem.",
			Explanation: explanation, Evidence: evidence}
	case latest != "":
		r = Result{Status: apitypes.DoctorInfo, Summary: name + " can run. Version " + latest + " is available.",
			Explanation: "Open the Engines tab of the Models page to install it.", Evidence: evidence}
	default:
		r = Result{Status: apitypes.DoctorOK, Summary: name + " can run.", Evidence: evidence}
	}
	if drv.old {
		applyOldDriver(&r, name, drv)
	}
	// cuda_runtime_missing is a degraded problem of llama.cpp, so the note
	// applies to either state.
	if ref.ID == engine.LlamaCpp && hasProblem(start.Problems, "cuda_runtime_missing") {
		r.FieldNote = "FN-50"
	}
	return r
}

// cannotRunResult gives the state of a copy that cannot run. Where Spork does
// not install the engine, the next step is to remove the copy from Spork: the
// adapters find no build of the engine that is made for such a system.
func cannotRunResult(ref EngineRef, start enginemgr.Record, name string, installs bool, evidence []apitypes.DoctorEvidence) Result {
	explanation := "Open the Engines tab of the Models page and install " + ref.Name + " again."
	if !installs {
		explanation = "Spork does not install " + ref.Name + " on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of " + ref.Name + ", select Remove from Spork."
	}
	r := Result{Status: apitypes.DoctorWarn, Evidence: evidence}
	if libs := missingLibraries(start.Problems); len(libs) > 0 {
		r.Summary = name + " cannot run: " + joinNames(libs) + " " + isAre(len(libs)) + " missing."
		r.Explanation = explanation
		if installs {
			r.Explanation += " The install puts the missing libraries beside the program."
		}
		if ref.ID == engine.Basalt {
			r.FieldNote = "FN-32"
		}
	} else {
		r.Summary = name + " cannot run."
		r.Explanation = explanation
	}
	return r
}

// applyOldDriver puts the finding of an old driver on r. A copy that cannot
// run stays a warning and names the driver too. Any other copy gets the
// status info, so the driver counts once in the grade: the finding of
// driver.version already fails for it.
func applyOldDriver(r *Result, name string, drv driverFact) {
	const explanation = "Update the NVIDIA driver. The finding of the driver check has the steps."
	older := fmt.Sprintf("The NVIDIA driver %s is older than R%d.", drv.version, drv.floor)
	if r.Status == apitypes.DoctorWarn {
		r.Summary += " " + older
		r.Explanation += " " + explanation
	} else {
		r.Status = apitypes.DoctorInfo
		r.Summary = name + " is installed, and " + strings.ToLower(older[:1]) + older[1:]
		r.Explanation = explanation
	}
	if r.FieldNote == "" {
		r.FieldNote = drv.note
	}
}

// driverFact is what an engine check read about the NVIDIA driver.
type driverFact struct {
	// value is the evidence text.
	value string
	// version is the driver version, when it could be read.
	version string
	// floor is the oldest driver branch of the engine, or 0.
	floor int
	// old is true when the driver is older than floor.
	old bool
	// note is the field note of an old driver.
	note string
	// kept is the row that says how old the GPU facts are, when the profile
	// holds the facts of an earlier read (D1560). It is nil for the facts of
	// this read.
	kept []apitypes.DoctorEvidence
}

// engineDriverFloor returns the oldest driver branch that the engine needs on
// Windows on Arm, or 0 for an engine that needs no driver.
func engineDriverFloor(id engine.ID) int {
	switch id {
	case engine.Basalt, engine.LlamaCpp, engine.VLLM:
		return minDriverBranch
	}
	return 0
}

// readDriver reads the NVIDIA driver from the shared machine profile. The
// driver is checked on an RTX Spark and on Linux with an RTX GPU; the finding
// of machine.identity says why another machine is not checked. The kept row
// of the GPU facts comes from the same profile, so every result shows it.
func readDriver(ctx context.Context, profile *profileSource, id engine.ID) driverFact {
	p, err := profile.get(ctx)
	drv := driverOf(p, err, id)
	drv.kept = keptGPUEvidence(p)
	return drv
}

// driverOf gives the driver of an engine from the profile p, which holds the
// error of its read. A profile that could not be read gives no kept row.
func driverOf(p machine.Profile, err error, id engine.ID) driverFact {
	if err == nil && onRTXLinux(p) {
		return linuxDriverFact(p.GPU.DriverVersion, id)
	}
	if _, skipped := onlyOnSpark(p, err); skipped {
		return driverFact{value: "not checked on this machine"}
	}
	floor := engineDriverFloor(id)
	version := strings.TrimSpace(p.GPU.DriverVersion)
	branch, _, ok := parseDriver(version)
	if !ok {
		return driverFact{value: "not read"}
	}
	return driverFact{
		value:   fmt.Sprintf("%s, R%d or newer needed", version, floor),
		version: version,
		floor:   floor,
		old:     floor > 0 && branch < floor,
		note:    "FN-32",
	}
}

// linuxDriverFact reads the NVIDIA driver of Linux for an engine. Basalt is
// the engine that needs the branch R580 on Linux (FN-49). No source names a
// floor for another engine on Linux, so that engine gets the version alone.
func linuxDriverFact(version string, id engine.ID) driverFact {
	version = strings.TrimSpace(version)
	d, ok := parseLinuxDriver(version)
	if !ok {
		return driverFact{value: "not read"}
	}
	if id != engine.Basalt {
		return driverFact{value: version, version: version}
	}
	const floor = 580
	return driverFact{
		value:   fmt.Sprintf("%s, R%d or newer needed", version, floor),
		version: version,
		floor:   floor,
		old:     d[0] < floor,
		note:    "FN-49",
	}
}

// defaultReleaseLimit bounds the read of the release list when the source
// gives no limit.
const defaultReleaseLimit = 2 * time.Second

// errNoReleases is the error of a source without a reader of the releases.
var errNoReleases = errors.New("the engine source has no reader of the releases")

// readReleases reads the cached release list of the engine under the limit of
// the source. A read that is not done by then is an error. The read goroutine
// ends when Releases returns, and it sends its answer to a buffered channel
// that nothing waits for after the limit, so it never blocks.
func readReleases(ctx context.Context, src *EngineSource, id engine.ID) (apitypes.EngineReleases, error) {
	if src.Releases == nil {
		return apitypes.EngineReleases{}, errNoReleases
	}
	limit := src.ReleaseLimit
	if limit <= 0 {
		limit = defaultReleaseLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type answer struct {
		res apitypes.EngineReleases
		err error
	}
	done := make(chan answer, 1)
	go func() {
		res, err := src.Releases(ctx, id)
		done <- answer{res, err}
	}()
	select {
	case a := <-done:
		return a.res, a.err
	case <-ctx.Done():
		return apitypes.EngineReleases{}, fmt.Errorf("read the releases of %s: %w", id, ctx.Err())
	}
}

// updateState says what the cached release list tells about the copy that a
// start uses. It returns the evidence text and, when a stable release is newer,
// its version. A pre-release alone is no update.
func updateState(res apitypes.EngineReleases, err error) (note, latest string) {
	if err != nil || res.CheckedAt == nil {
		return "not checked", ""
	}
	if !res.DefaultComparable {
		return "not compared: the copy comes from another repository", ""
	}
	for _, r := range res.Releases {
		if res.Latest != "" && r.Version == res.Latest && r.Newer && !r.Prerelease {
			return res.Latest + " available", res.Latest
		}
	}
	return "no newer release", ""
}

// engineEvidence lists the values of the copy that a start uses. It holds no
// folder and no program path. Where Spork does not install the engine, a
// problem shows its code alone, because its text can say to install the copy
// again.
func engineEvidence(start enginemgr.Record, all []enginemgr.Record, installs bool) []apitypes.DoctorEvidence {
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
		if detail := problemDetail(p); installs && detail != "" {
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
