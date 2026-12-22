package advisor

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// Code is a stable name of a cause, for programs, such as "commit_limit".
type Code string

// Action is the one thing that the page offers for a cause.
type Action string

// The actions of an advice.
const (
	// ActionNone means that the advice offers no action.
	ActionNone Action = ""
	// ActionLoadAgain loads the same model with its saved settings.
	ActionLoadAgain Action = apitypes.AdviceActionLoadAgain
	// ActionLaunchSettings opens the launch settings of the model.
	ActionLaunchSettings Action = apitypes.AdviceActionLaunchSettings
	// ActionDoctor opens the Doctor page.
	ActionDoctor Action = apitypes.AdviceActionDoctor
	// ActionEngines opens the Engines tab of the Models page.
	ActionEngines Action = apitypes.AdviceActionEngines
	// ActionModels opens the Models page.
	ActionModels Action = apitypes.AdviceActionModels
	// ActionReport opens the bug form on GitHub, which the person opens.
	ActionReport Action = apitypes.AdviceActionReport
)

// Advice says why a load failed and what to do next.
type Advice struct {
	// Code is the cause. It is stable.
	Code Code
	// Certain is false when the cause is inferred. The cause text then says
	// "probably", or, for the rule unknown, that Spork does not know.
	Certain bool
	// Cause is one or two sentences in plain words. It holds no log text.
	Cause string
	// NextStep is one sentence.
	NextStep string
	// Action is the one action that the page offers.
	Action Action
	// FieldNote names a field note that says what the rule says, such as
	// "FN-07". It is empty when no note says it.
	FieldNote string
	// Setting is the launch setting that the log names, when the start sent
	// that key. It is empty otherwise. It is set only for a refused setting.
	Setting string
	// Harmless holds the indexes of the log lines that are expected noise,
	// into the LogTail of the input. It is never nil.
	Harmless []int
}

// Input is what the advisor reads about a failed start.
type Input struct {
	// GOOS is the system of the daemon, as runtime.GOOS gives it. "linux"
	// selects the Linux texts and the Linux driver floor. Any other value, and
	// the empty one, selects those of Windows.
	GOOS string
	// Engine is the engine of the instance.
	Engine engine.ID
	// Failure is the failure code of the instance, one of the Failure codes
	// of the wire types. It is empty when none applies.
	Failure string
	// Class is the class that the engine adapter gave the exit.
	Class engine.ExitClass
	// ExitCode is the exit code of the process. It is valid when ExitKnown.
	ExitCode int
	// ExitKnown is false when Spork ended the process itself, or nobody saw
	// the exit.
	ExitKnown bool
	// LogTail holds the last lines of the engine log, masked by the caller.
	LogTail []string
	// Settings holds the option keys that the start sent.
	Settings []string
	// Facts holds machine facts that a rule may read.
	Facts Facts
}

// Facts holds machine facts that the caller reads before it asks for advice.
type Facts struct {
	// DriverVersion is the NVIDIA driver version, such as "621.12". It is
	// empty when unknown.
	DriverVersion string
}

// The bounds of the log that the advisor reads. The advisor reads at most the
// last maxLogLines lines, and each line at most maxLineBytes bytes.
const (
	maxLogLines  = 200
	maxLineBytes = 4 << 10
)

// Advise returns the advice for a failed start. It always returns a code, a
// cause and a next step. An input that matches no rule gets the rule
// "unknown".
//
// Advise reads only the last 200 lines of in.LogTail, and it cuts each of them
// to 4 KiB on a rune boundary. Harmless holds indexes into in.LogTail, and
// every index is inside it.
func Advise(in Input) Advice {
	start := 0
	if n := len(in.LogTail); n > maxLogLines {
		start = n - maxLogLines
	}
	lines := make([]string, 0, len(in.LogTail)-start)
	for _, line := range in.LogTail[start:] {
		lines = append(lines, cutLine(line))
	}
	rel := harmless(in.Engine, lines)
	kept := keepLines(lines, rel)
	advice := choose(in, view{lines: kept, text: strings.ToLower(strings.Join(kept, "\n"))})
	advice.Harmless = make([]int, len(rel))
	for i, r := range rel {
		advice.Harmless[i] = r + start
	}
	return advice
}

// cutLine returns the line cut to maxLineBytes, on a rune boundary.
func cutLine(s string) string {
	if len(s) <= maxLineBytes {
		return s
	}
	cut := maxLineBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// choose applies the rules in three stages. The first stage holds the rules
// with an exit code or a failure code. The second holds the rules with a log
// pattern: the pattern that the log names last wins, and on a tie the rule
// that comes first in Rules wins. The third holds the rules of a class alone,
// which come in the order of Rules.
//
// The memory guard runs after the first stage, so an explicit cause is kept
// even when the class says out of memory and the log has no memory line that
// is not noise.
func choose(in Input, v view) Advice {
	rules := Rules()
	for i := range rules {
		rules[i] = rules[i].on(in.GOOS)
	}
	for _, r := range rules {
		if !r.explicit() {
			continue
		}
		if _, certain, ok := r.match(in, v); ok {
			return build(r, in, v, certain)
		}
	}
	// Expected noise is never the cause: an out of memory class with no
	// memory line that is not noise is unknown.
	if in.Class == engine.ExitOutOfMemory && !hasOOMEvidence(rules, v.text) {
		return build(ruleOf(rules, "unknown"), in, v, false)
	}
	var best *Rule
	bestCertain, bestPos := false, -2
	for i := range rules {
		r := rules[i]
		if !r.patterned() || r.explicit() {
			continue
		}
		pos, certain, ok := r.match(in, v)
		if ok && pos > bestPos {
			best, bestCertain, bestPos = &rules[i], certain, pos
		}
	}
	if best != nil {
		return build(*best, in, v, bestCertain)
	}
	for _, r := range rules {
		if r.explicit() || r.patterned() {
			continue
		}
		if _, certain, ok := r.match(in, v); ok {
			return build(r, in, v, certain)
		}
	}
	return build(ruleOf(rules, "unknown"), in, v, false)
}

// build makes the advice of a rule. The setting name enters the text only when
// the log names it and the start sent it.
func build(r Rule, in Input, v view, certain bool) Advice {
	a := Advice{
		Code:      r.Code,
		Certain:   certain,
		Cause:     r.Cause,
		NextStep:  r.NextStep,
		Action:    r.Action,
		FieldNote: r.FieldNote,
	}
	if !certain && r.CauseProbably != "" {
		a.Cause = r.CauseProbably
	}
	if !certain && r.NextStepProbably != "" {
		a.NextStep = r.NextStepProbably
	}
	if r.Code == "setting_refused" {
		a.Setting = blamedSetting(v.lines, in.Settings)
		if a.Setting != "" {
			a.Cause = strings.ReplaceAll(r.CauseNamed, "{setting}", a.Setting)
			a.NextStep = strings.ReplaceAll(r.NextStepNamed, "{setting}", a.Setting)
		}
	}
	return a
}

// ruleOf returns the rule with the code. It panics when the code is unknown,
// which a test of the rules rules out.
func ruleOf(rules []Rule, code Code) Rule {
	for _, r := range rules {
		if r.Code == code {
			return r
		}
	}
	panic("advisor: no rule with code " + string(code))
}

// hasOOMEvidence reports whether a line that is not noise names a memory
// failure. A class of out of memory without such a line is not believed.
func hasOOMEvidence(rules []Rule, text string) bool {
	if anyIn(text, genericOOM) {
		return true
	}
	// The zero-room line of Basalt is not a rule of the out of memory class, so
	// the guard names it here. A log can hold a page-locked line before it.
	if anyIn(text, noRoomForContextPatterns()) {
		return true
	}
	for _, r := range rules {
		if !slices.Contains(r.Classes, engine.ExitOutOfMemory) {
			continue
		}
		if anyIn(text, r.Patterns) {
			return true
		}
		for _, p := range r.WordPatterns {
			if lastOnFailureLine(text, p) >= 0 {
				return true
			}
		}
	}
	return false
}

// genericOOM holds the words of an out of memory line that no rule names
// alone. They are the messages of the adapters.
var genericOOM = []string{
	"out of memory", "out_of_memory", "outofmemory", "failed to allocate",
	"unable to allocate", "bad_alloc",
}

// optionInLog finds an option name after a blank, a quote, a colon or an equal
// sign. A path with dashes in it does not match. It is the same pattern as the
// Basalt adapter's blamedOption, which is not exported.
var optionInLog = regexp.MustCompile("(?:^|[\\s'\"`(:=])--([a-z][a-z0-9]*(?:-[a-z0-9]+)*)(?:$|[^A-Za-z0-9_-])")

// namesOption reports whether an error line of the log names a plain option.
// It does not look at the settings that the start sent.
func namesOption(lines []string) bool {
	for _, line := range lines {
		if !hasErrorWord(strings.ToLower(line)) {
			continue
		}
		for _, m := range optionInLog.FindAllStringSubmatch(line, -1) {
			if engine.CheckKey(m[1]) == nil {
				return true
			}
		}
	}
	return false
}

// blamedSetting returns the first option that the log names on an error line,
// when the start sent that option. It returns an empty text otherwise.
func blamedSetting(lines []string, sent []string) string {
	for _, line := range lines {
		if !hasErrorWord(strings.ToLower(line)) {
			continue
		}
		for _, m := range optionInLog.FindAllStringSubmatch(line, -1) {
			if engine.CheckKey(m[1]) == nil && slices.Contains(sent, m[1]) {
				return m[1]
			}
		}
	}
	return ""
}

// hasErrorWord reports whether a lower-case line says that something failed.
func hasErrorWord(lower string) bool {
	for _, w := range []string{"refus", "error", "invalid", "unknown", "unrecognized", "expected", "not allowed", "cannot"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// systemLinux is the name that runtime.GOOS gives Linux.
const systemLinux = "linux"

// The oldest NVIDIA driver branch with which CUDA works for the engines: on
// Windows on Arm (FN-32), and on Linux (FN-49). The doctor package holds the
// first number, unexported, so this package cannot read it.
const (
	minDriverBranch      = 616
	minDriverBranchLinux = 580
)

// driverBranch returns the branch of a driver version, such as 621 for
// "621.12". It returns false when the version has no branch.
func driverBranch(version string) (int, bool) {
	head, _, _ := strings.Cut(version, ".")
	if head == "" {
		return 0, false
	}
	n, err := strconv.Atoi(head)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// driverTooOld reports whether the known driver is older than the branch that
// the system needs.
func driverTooOld(goos string, f Facts) bool {
	floor := minDriverBranch
	if goos == systemLinux {
		floor = minDriverBranchLinux
	}
	branch, ok := driverBranch(f.DriverVersion)
	return ok && branch < floor
}

// keepLines returns the lines that are not expected noise. The drop indexes
// are indexes into lines.
func keepLines(lines []string, drop []int) []string {
	gone := make([]bool, len(lines))
	for _, i := range drop {
		gone[i] = true
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if !gone[i] {
			out = append(out, line)
		}
	}
	return out
}

// anyIn reports whether the text holds one of the patterns.
func anyIn(text string, patterns []string) bool {
	for _, p := range patterns {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}
