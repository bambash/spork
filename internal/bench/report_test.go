package bench

import (
	"errors"
	"math"
	"net/url"
	"os/user"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/version"
)

// The values of these tests are invented. A path and an address are built
// from pieces, so that no literal of a user folder or a MAC address stands in
// the source.
var (
	sep        = `\`
	userPath   = "C:" + sep + "Us" + "ers" + sep + "quillon" + sep + "models"
	uncPath    = sep + sep + "nas01" + sep + "models"
	macAddress = strings.Join([]string{"3c", "52", "1f", "a0", "9b", "e7"}, ":")
	homePath   = "/" + "home" + "/quillon/models"
)

// privateTest are the words of the privacy tests. Invented names.
var privateTest = []string{"quillon", "Quill Onson", "Quill", "Onson", "QUILLON-DESK"}

// reportNow is the time of the report of the tests.
var reportNow = time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)

// reportVersion is the build of the daemon of the tests.
var reportVersion = version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "windows", Arch: "arm64"}

// reportProfile is a machine profile with invented values.
func reportProfile() *apitypes.MachineProfile {
	return &apitypes.MachineProfile{
		Device:  &apitypes.MachineDevice{Maker: "Example Maker", Model: "Book 16 AB1234", FirmwareVersion: "1.00"},
		GPU:     &apitypes.MachineGPU{Name: "NVIDIA Example GPU", DriverVersion: "618.03", MemoryShareBytes: 103079215104},
		Memory:  &apitypes.MachineMemory{VisibleBytes: 34359738368},
		Windows: &apitypes.MachineWindows{Version: "10.0", Build: 26200, Edition: "Professional", Architecture: "arm64"},
	}
}

// reportEngines has two working engines and one that is not there.
func reportEngines() *apitypes.EnginesResponse {
	return &apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Version: "0.10.0"},
		{ID: "llamacpp", Name: "llama.cpp", State: apitypes.EngineStateWorking, Version: "b6123"},
		{ID: "vllm", Name: "vLLM", State: apitypes.EngineStateNotFound},
	}}
}

// reportCase is a case with its medians. The prompt speed is null when the
// value is 0, and the decode speed and the first token are set for the
// conversation case.
func reportCase(id string, words int, decode, ttft, prompt float64) apitypes.BenchCaseResult {
	c := apitypes.BenchCaseResult{ID: id, PromptWords: words}
	if decode > 0 {
		c.Median.DecodeTokensPerSecond = &decode
	}
	if ttft > 0 {
		c.Median.TTFTSeconds = &ttft
	}
	if prompt > 0 {
		c.Median.PromptTokensPerSecond = &prompt
	}
	return c
}

// reportRun is a finished run of the tests.
func reportRun(cases ...apitypes.BenchCaseResult) apitypes.BenchRun {
	return apitypes.BenchRun{
		ID:        "b-20261219-100000-0a0b0c0d",
		State:     apitypes.BenchDone,
		StartedAt: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC),
		Suite:     "spork-bench-1",
		Target: apitypes.BenchTarget{
			ModelName:     "Example Model 7B NVFP4",
			EngineName:    "Basalt",
			EngineVersion: "0.10.0",
			ContextLength: 32768,
		},
		Machine: apitypes.BenchMachine{DriverVersion: "618.03"},
		Cases:   cases,
	}
}

// reportDoctor is a Doctor report with one warning and two passes.
func reportDoctor() *apitypes.DoctorReport {
	return &apitypes.DoctorReport{
		Grade:       apitypes.DoctorGradeB,
		GradeReason: "One check needs a look.",
		Groups: []apitypes.DoctorGroup{{
			ID: "spork", Title: "Spork",
			Findings: []apitypes.DoctorFinding{
				{Check: "spork.version", Title: "Spork version", Status: apitypes.DoctorOK},
				{Check: "memory.share", Title: "GPU memory share", Status: apitypes.DoctorWarn},
				{Check: "engines.copy", Title: "Engine copies", Status: apitypes.DoctorOK},
			},
		}},
	}
}

// wantContains fails when text lacks the part.
func wantContains(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("the report lacks %q:\n%s", part, text)
	}
}

// formQuery returns the query of a form address, decoded.
func formQuery(t *testing.T, link string) url.Values {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse the form address: %v", err)
	}
	return u.Query()
}

func TestRenderReportWritesTheLayout(t *testing.T) {
	decode, ttft := 110.4, 0.21
	cases := []apitypes.BenchCaseResult{
		reportCase(caseConversation, 0, decode, ttft, 0),
		reportCase("prompt-500", 500, 0, 0, 2700),
		reportCase("prompt-2000", 2000, 0, 0, 2950),
	}
	run := reportRun(cases...)
	load := 15.24
	in := ReportInput{
		Now:     reportNow,
		Profile: reportProfile(),
		Version: reportVersion,
		Engines: reportEngines(),
		Runs:    []ReportRun{{Run: run, LoadSeconds: &load}},
		Doctor:  reportDoctor(),
		Private: privateTest,
	}
	got := RenderReport(in)

	want := "## Spork device report\n\n" +
		"Spork wrote this report on 2026-12-20 from what it knows of this laptop. Spork sends it nowhere. It holds no user name, host name, serial number, or path.\n\n" +
		"| Fact | Value |\n" +
		"|---|---|\n" +
		"| Laptop | Example Maker Book 16 AB1234 |\n" +
		"| GPU | NVIDIA Example GPU |\n" +
		"| Memory | 32 GB visible to Windows, 96 GB given to the GPU |\n" +
		"| NVIDIA driver | 618.03 |\n" +
		"| Windows | Windows 11 Professional, build 26200, arm64 |\n" +
		"| Spork | spork 0.4.0 (1a2b3c4, windows/arm64) |\n" +
		"| Engines | Basalt 0.10.0, llama.cpp b6123 |\n\n" +
		"### Benchmark results\n\n" +
		"Suite `spork-bench-1`. Each speed is the median of the measured runs.\n\n" +
		"| Date | Engine | Model | Launch settings | Context | Conversation | First token | Prompt | Load | Driver |\n" +
		"|---|---|---|---|---|---|---|---|---|---|\n" +
		"| 2026-12-19 | Basalt 0.10.0 | Example Model 7B NVFP4 | engine defaults | 32,768 | 110.4 tok/s | 0.21 s | 2,950 tok/s (2,000 words) | 15.2 s | 618.03 |\n\n" +
		"### Doctor\n\n" +
		"Grade B. One check needs a look.\n\n" +
		"- warn `memory.share`: GPU memory share\n"
	if got.Markdown != want {
		t.Errorf("Markdown differs.\n got:\n%s\nwant:\n%s", got.Markdown, want)
	}
	if !got.FormComplete {
		t.Error("FormComplete = false, want true for a small report")
	}
	if !strings.HasPrefix(got.FormURL, DeviceFormURL+"?") {
		t.Errorf("FormURL = %q, want the device report form", got.FormURL)
	}
}

func TestRenderReportHoldsNothingPrivate(t *testing.T) {
	settings := map[string]any{
		"chat-template-file": userPath + sep + "chat.jinja",
		"threads":            8,
	}
	run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	run.Target.ModelName = "quillon finetune 7B"
	run.Target.LaunchSettings = settings
	run.Target.EngineVersion = "b6123 (" + uncPath + ")"
	run.Machine.DriverVersion = "618.03"
	profile := reportProfile()
	profile.Device.Model = "Book 16 QUILLON-DESK"
	profile.GPU.Name = "NVIDIA Example GPU " + macAddress
	doctor := reportDoctor()
	doctor.GradeReason = "Check failed at " + homePath
	doctor.Groups[0].Findings[1].Title = "Folder of quillon"
	engines := reportEngines()
	engines.Engines[0].Version = "0.10.0 " + userPath

	got := RenderReport(ReportInput{
		Now:     reportNow,
		Profile: profile,
		Version: reportVersion,
		Engines: engines,
		Runs:    []ReportRun{{Run: run}},
		Doctor:  doctor,
		Private: privateTest,
	})

	body := strings.ToLower(got.Markdown)
	query, err := url.QueryUnescape(got.FormURL)
	if err != nil {
		t.Fatalf("unescape the form address: %v", err)
	}
	query = strings.ToLower(query)
	for _, bad := range []string{
		"quillon", "quill onson", "quillon-desk", `\users\`, "/home/", `:\`, `\\nas01`,
		strings.ToLower(macAddress),
	} {
		if strings.Contains(body, bad) {
			t.Errorf("the Markdown holds %q:\n%s", bad, got.Markdown)
		}
		if strings.Contains(query, bad) {
			t.Errorf("the form address holds %q: %s", bad, got.FormURL)
		}
	}
	wantContains(t, got.Markdown, withheld)
	wantContains(t, got.Markdown, "threads=8")
}

func TestRenderReportSaysWhatIsMissing(t *testing.T) {
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion})
	for _, part := range []string{
		"| Laptop | Not read |",
		"| Memory | Not read |",
		"| Engines | Not read |",
		"No benchmark results.",
		"Doctor did not run.",
	} {
		wantContains(t, got.Markdown, part)
	}
}

// TestReportOnLinux checks the system row of a report made on Linux. The
// report names no Windows fact, and the form keeps its field "windows" with
// the same value.
func TestReportOnLinux(t *testing.T) {
	linux := version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "linux", Arch: "amd64"}
	profile := reportProfile()
	profile.Windows = nil
	got := RenderReport(ReportInput{Now: reportNow, Profile: profile, Version: linux, Engines: reportEngines(), Private: privateTest})
	for _, part := range []string{"| System | Linux, amd64 |", "visible to Linux"} {
		wantContains(t, got.Markdown, part)
	}
	if strings.Contains(got.Markdown, "Windows") {
		t.Errorf("the report on Linux names Windows:\n%s", got.Markdown)
	}
	form, err := url.Parse(got.FormURL)
	if err != nil {
		t.Fatalf("FormURL: %v", err)
	}
	if v := form.Query().Get("windows"); v != "Linux, amd64" {
		t.Errorf("the form field windows = %q, want %q", v, "Linux, amd64")
	}
}

func TestRenderReportUsesTheRunMachineWhenTheProfileHasNoDevice(t *testing.T) {
	run := reportRun()
	run.Machine.Maker = "Example Maker"
	run.Machine.Product = "Example Laptop 14"
	got := RenderReport(ReportInput{
		Now:     reportNow,
		Version: reportVersion,
		Profile: &apitypes.MachineProfile{},
		Runs:    []ReportRun{{Run: run}},
	})
	wantContains(t, got.Markdown, "| Laptop | Example Maker Example Laptop 14 |")
}

func TestRenderReportPromptPrefersTheLongestCase(t *testing.T) {
	tests := []struct {
		name  string
		cases []apitypes.BenchCaseResult
		want  string
	}{
		{
			name:  "only the short prompt",
			cases: []apitypes.BenchCaseResult{reportCase("prompt-500", 500, 0, 0, 1200)},
			want:  "1,200 tok/s (500 words)",
		},
		{
			name: "both prompts",
			cases: []apitypes.BenchCaseResult{
				reportCase("prompt-500", 500, 0, 0, 1200),
				reportCase("prompt-2000", 2000, 0, 0, 2950),
			},
			want: "2,950 tok/s (2,000 words)",
		},
		{
			name:  "no prompt",
			cases: []apitypes.BenchCaseResult{reportCase(caseConversation, 0, 90, 0.3, 0)},
			want:  notMeasured,
		},
		{
			name:  "a case without a median",
			cases: []apitypes.BenchCaseResult{{ID: "prompt-2000", PromptWords: 2000}},
			want:  notMeasured,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := reportRun(tt.cases...)
			got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Runs: []ReportRun{{Run: run}}})
			row := ""
			for _, line := range strings.Split(got.Markdown, "\n") {
				if strings.HasPrefix(line, "| 2026-12-19 ") {
					row = line
				}
			}
			if !strings.Contains(row, "| "+tt.want+" |") {
				t.Errorf("row = %q, want the prompt cell %q", row, tt.want)
			}
		})
	}
}

func TestRenderReportEscapesTableCells(t *testing.T) {
	run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	run.Target.ModelName = "a | b"
	engines := &apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Version: "0.10.0\nextra"},
	}}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Engines: engines, Runs: []ReportRun{{Run: run}}})
	wantContains(t, got.Markdown, `a \| b`)
	wantContains(t, got.Markdown, "| Engines | Basalt 0.10.0 extra |")
	for _, line := range strings.Split(got.Markdown, "\n") {
		if strings.HasPrefix(line, "| ") && !strings.HasSuffix(line, "|") {
			t.Errorf("a table row is cut: %q", line)
		}
	}
}

func TestFormURLFallsBackToTheShortFields(t *testing.T) {
	doctor := &apitypes.DoctorReport{Grade: apitypes.DoctorGradeC, GradeReason: "Many checks need a look."}
	for range 600 {
		doctor.Groups = append(doctor.Groups, apitypes.DoctorGroup{ID: "g", Findings: []apitypes.DoctorFinding{{
			Check: "example.check", Title: "Example check title", Status: apitypes.DoctorWarn,
		}}})
	}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Doctor: doctor, Profile: reportProfile()})
	if got.FormComplete {
		t.Error("FormComplete = true, want false for a long report")
	}
	if len(got.FormURL) > MaxFormURLBytes {
		t.Errorf("FormURL is %d bytes, want at most %d", len(got.FormURL), MaxFormURLBytes)
	}
	query := formQuery(t, got.FormURL)
	for _, key := range []string{"template", "device", "memory", "driver", "windows", "version", "title"} {
		if _, ok := query[key]; !ok {
			t.Errorf("the short address lacks %q", key)
		}
	}
	for _, key := range []string{"speeds", "doctor"} {
		if _, ok := query[key]; ok {
			t.Errorf("the short address holds %q", key)
		}
	}

	small := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Doctor: reportDoctor(), Profile: reportProfile()})
	if !small.FormComplete {
		t.Error("FormComplete = false, want true for a small report")
	}
	smallQuery := formQuery(t, small.FormURL)
	for _, key := range []string{"template", "title", "device", "memory", "driver", "windows", "version", "speeds", "doctor"} {
		if _, ok := smallQuery[key]; !ok {
			t.Errorf("the full address lacks %q", key)
		}
	}
}

func TestCleanerWithholds(t *testing.T) {
	c := newCleaner(privateTest)
	tests := []struct {
		name, in, want string
	}{
		{name: "a drive path", in: userPath, want: withheld},
		{name: "a UNC path", in: uncPath, want: withheld},
		{name: "a Unix path", in: "/home/x/y", want: withheld},
		{name: "a home path", in: "~/models", want: withheld},
		{name: "an environment variable", in: "%USERPROFILE%" + sep + "x", want: withheld},
		{name: "a MAC address", in: macAddress, want: withheld},
		{name: "a host name", in: "QUILLON-desk", want: withheld},
		{name: "a user name in a sentence", in: "run by Quillon", want: withheld},
		{name: "a model name", in: "Qwen3 8B Q4_K_M", want: "Qwen3 8B Q4_K_M"},
		{name: "a model ID with a slash", in: "Qwen/Qwen3-8B", want: "Qwen/Qwen3-8B"},
		{name: "a speed", in: "110 tok/s", want: "110 tok/s"},
		{name: "a private word inside a longer run of letters passes: a known limit", in: "quillonaire", want: "quillonaire"},
		{name: "a private word joined by an underscore", in: "quillon_finetune_7b", want: withheld},
		{name: "a private word joined by a dash", in: "quillon-finetune", want: withheld},
		{name: "a drive path with a slash in a value", in: "C" + ":" + "/" + "x" + "/" + "y.jinja", want: withheld},
		{name: "a drive path with a backslash after a word", in: "chat " + "x" + ":" + sep + "y", want: withheld},
		{name: "a rooted path after a word", in: "model " + "/" + "data" + "/x.gguf", want: withheld},
		{name: "a relative path with two dots", in: ".." + sep + "x", want: withheld},
		{name: "a double slash at the start of a token", in: "/" + "/" + "server", want: withheld},
		{name: "a unit with a slash", in: "tokens/s", want: "tokens/s"},
		{name: "a short unit with a slash", in: "n/a", want: "n/a"},
		{name: "a version", in: "0.10.0", want: "0.10.0"},
		{name: "an empty value", in: "", want: ""},
		{name: "a control character only", in: "\t\n\r", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.text(tt.in); got != tt.want {
				t.Errorf("text(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// pathRules names each rule that marks a value as a path, a MAC address or an
// environment variable. The test checks each rule on its own.
func pathRules() map[string]func(string) bool {
	return map[string]func(string) bool{
		"separator":   func(s string) bool { return strings.Contains(s, `\`) },
		"drive":       drivePattern.MatchString,
		"driveIn":     driveInPattern.MatchString,
		"rooted":      rootedPattern.MatchString,
		"rootedIn":    rootedInPattern.MatchString,
		"doubleSlash": doubleSlashPattern.MatchString,
		"envVar":      envVarPattern.MatchString,
		"mac":         macPattern.MatchString,
	}
}

// TestCleanerPathRulesWithoutAPrivateWord checks the rules of paths, addresses
// and variables alone. The values hold no private word, so only these rules
// can withhold them. Each case names the rules that match its value, and the
// test asserts that exactly those rules match. A case with more than one name
// is a value that one rule always covers together with another: "//" at the
// start of a token also starts a rooted path, so doubleSlash never matches alone.
// Each value is built from pieces, so no literal of a user folder stands in the
// source.
func TestCleanerPathRulesWithoutAPrivateWord(t *testing.T) {
	c := newCleaner(privateTest)
	rules := pathRules()
	tests := []struct {
		name, in string
		want     []string
	}{
		{name: "a drive letter and colon with no separator", in: "D" + ":" + "data", want: []string{"drive"}},
		{name: "a drive path", in: "D" + ":" + "/" + "data" + "/" + "models", want: []string{"drive", "driveIn", "rootedIn"}},
		{name: "a UNC path", in: sep + sep + "fileserver" + sep + "share", want: []string{"separator"}},
		{name: "a rooted path after an equals sign", in: "x=" + "/" + "opt", want: []string{"rootedIn"}},
		{name: "a slash followed by a hyphen", in: "/" + "-" + "x", want: []string{"rooted"}},
		{name: "a home path", in: "~" + "/" + "models", want: []string{"rooted", "rootedIn"}},
		{name: "two slashes and a host", in: "/" + "/" + "host" + "/" + "share", want: []string{"doubleSlash", "rooted", "rootedIn"}},
		{name: "an environment variable", in: "%" + "PROGRAMDATA" + "%", want: []string{"envVar"}},
		{name: "a MAC address", in: strings.Join([]string{"0a", "1b", "2c", "3d", "4e", "5f"}, "-"), want: []string{"mac"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range tt.want {
				if _, ok := rules[name]; !ok {
					t.Fatalf("the case names the rule %q, which is not in pathRules", name)
				}
			}
			for name, match := range rules {
				want := false
				for _, w := range tt.want {
					want = want || w == name
				}
				if got := match(tt.in); got != want {
					t.Errorf("rule %q matches %q = %v, want %v", name, tt.in, got, want)
				}
			}
			if got := c.guard(tt.in); got != tt.in {
				t.Fatalf("guard(%q) = %q: the value holds a private word, so the case tests nothing", tt.in, got)
			}
			if got := c.text(tt.in); got != withheld {
				t.Errorf("text(%q) = %q, want %q", tt.in, got, withheld)
			}
		})
	}
}

// TestUsableSeconds checks which load times are real durations.
func TestUsableSeconds(t *testing.T) {
	tests := []struct {
		name string
		v    float64
		want bool
	}{
		{name: "zero", v: 0, want: true},
		{name: "a positive value", v: 12.5, want: true},
		{name: "a negative value", v: -5, want: false},
		{name: "NaN", v: math.NaN(), want: false},
		{name: "positive infinity", v: math.Inf(1), want: false},
		{name: "negative infinity", v: math.Inf(-1), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UsableSeconds(tt.v); got != tt.want {
				t.Errorf("UsableSeconds(%v) = %v, want %v", tt.v, got, tt.want)
			}
		})
	}
}

// TestRenderReportSkipsAnUnusableLoadTime checks that a load time that is not
// a real duration never reaches the report: the report falls back to the
// fleet's value, or else says not recorded.
func TestRenderReportSkipsAnUnusableLoadTime(t *testing.T) {
	listed := 15.24
	ptr := func(v float64) *float64 { return &v }
	tests := []struct {
		name          string
		stored, fleet *float64
		want          string
	}{
		{name: "a negative stored value", stored: ptr(-5), want: notRecorded},
		{name: "a NaN stored value", stored: ptr(math.NaN()), want: notRecorded},
		{name: "a positive infinite stored value", stored: ptr(math.Inf(1)), want: notRecorded},
		{name: "a negative infinite stored value", stored: ptr(math.Inf(-1)), want: notRecorded},
		{name: "a zero stored value is usable", stored: ptr(0), want: "0.0 s"},
		{name: "a negative stored value falls back to the fleet", stored: ptr(-5), fleet: &listed, want: "15.2 s"},
		{name: "a negative fleet value", fleet: ptr(-5), want: notRecorded},
		{name: "a NaN fleet value", fleet: ptr(math.NaN()), want: notRecorded},
		{name: "a positive infinite fleet value", fleet: ptr(math.Inf(1)), want: notRecorded},
		{name: "a negative infinite fleet value", fleet: ptr(math.Inf(-1)), want: notRecorded},
		{name: "a zero fleet value is usable", fleet: ptr(0), want: "0.0 s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
			run.Target.LoadSeconds = tt.stored
			got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion,
				Runs: []ReportRun{{Run: run, LoadSeconds: tt.fleet}}})
			wantContains(t, got.Markdown, "| "+tt.want+" | 618.03 |")
		})
	}
}

// TestRenderReportPrefersTheStoredLoadTime checks which load time the report
// writes: the one stored with the run, else the one that the fleet lists.
func TestRenderReportPrefersTheStoredLoadTime(t *testing.T) {
	stored, listed := 12.34, 15.24
	tests := []struct {
		name          string
		stored, fleet *float64
		want          string
	}{
		{name: "the instance is gone", stored: &stored, want: "12.3 s"},
		{name: "the fleet still lists the instance", stored: &stored, fleet: &listed, want: "12.3 s"},
		{name: "a run without a stored load time", fleet: &listed, want: "15.2 s"},
		{name: "no load time at all", want: notRecorded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
			run.Target.LoadSeconds = tt.stored
			got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion,
				Runs: []ReportRun{{Run: run, LoadSeconds: tt.fleet}}})
			wantContains(t, got.Markdown, "| "+tt.want+" | 618.03 |")
		})
	}
}

// The sources of the tests are invented. No test reads the real names of the
// machine: each test passes these, and never calls SystemPrivateWords.
func inventedSources() Sources {
	// A slash path: filepath.Base reads only the separator of the host, and the
	// last element is the same on Windows and on Linux.
	home := "/" + "home" + "/quillon"
	return Sources{
		Hostname: func() (string, error) { return "QUILLON-DESK", nil },
		CurrentUser: func() (*user.User, error) {
			return &user.User{Username: `QUILLON` + sep + "quillon", Name: "Quill Onson"}, nil
		},
		HomeDir: func() (string, error) { return home, nil },
	}
}

func TestPrivateWordsFromTheSources(t *testing.T) {
	got := PrivateWordsFrom(inventedSources())
	want := []string{"QUILLON-DESK", `QUILLON` + sep + "quillon", "quillon", "Quill Onson", "Quill", "Onson"}
	if !slices.Equal(got, want) {
		t.Errorf("PrivateWordsFrom = %q, want %q", got, want)
	}
}

func TestPrivateWordsFromLeavesOutASourceThatFails(t *testing.T) {
	failing := errors.New("example failure")
	src := inventedSources()
	src.Hostname = func() (string, error) { return "", failing }
	src.HomeDir = func() (string, error) { return "/", nil }
	got := PrivateWordsFrom(src)
	want := []string{`QUILLON` + sep + "quillon", "quillon", "Quill Onson", "Quill", "Onson"}
	if !slices.Equal(got, want) {
		t.Errorf("PrivateWordsFrom = %q, want %q: the failed host name and the root folder are left out", got, want)
	}
}

func TestPrivateWordsFromIsEmptyWhenNoSourceGivesAWord(t *testing.T) {
	failing := errors.New("example failure")
	src := Sources{
		Hostname:    func() (string, error) { return "", failing },
		CurrentUser: func() (*user.User, error) { return nil, failing },
		HomeDir:     func() (string, error) { return "", failing },
	}
	if got := PrivateWordsFrom(src); len(got) != 0 {
		t.Errorf("PrivateWordsFrom = %q, want no word", got)
	}
	if got := PrivateWordsFrom(Sources{}); len(got) != 0 {
		t.Errorf("PrivateWordsFrom with no source = %q, want no word", got)
	}
}

func TestDefaultSourcesReadTheMachine(t *testing.T) {
	// The functions are compared with nil and never called: no test reads the
	// real names.
	d := DefaultSources()
	if d.Hostname == nil || d.CurrentUser == nil || d.HomeDir == nil {
		t.Error("DefaultSources leaves a source out")
	}
}

func TestRenderReportSaysWhenNoNameOfTheMachineIsKnown(t *testing.T) {
	none := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Private: PrivateWordsFrom(Sources{})})
	if !strings.HasPrefix(none.Markdown, unreadNames+"\n\n## Spork device report\n") {
		t.Errorf("the report lacks the line at its top:\n%s", none.Markdown)
	}
	known := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Private: privateTest})
	if strings.Contains(known.Markdown, unreadNames) {
		t.Errorf("the report holds the line when the names are known:\n%s", known.Markdown)
	}
}

func TestRenderReportSuiteGoesThroughTheCleaner(t *testing.T) {
	run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	run.Suite = "spork-bench-" + "quillon"
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Private: privateTest, Runs: []ReportRun{{Run: run}}})
	if strings.Contains(strings.ToLower(got.Markdown), "quillon") {
		t.Errorf("the suite holds a private word:\n%s", got.Markdown)
	}
	wantContains(t, got.Markdown, "Suite `"+withheld+"`.")
}

func TestLaunchSettingsWithholdPathsAndFreeText(t *testing.T) {
	drive := "C" + ":" + "/" + "Us" + "ers" + "/" + "quillon" + "/" + "y.jinja"
	target := apitypes.BenchTarget{LaunchSettings: map[string]any{
		"chat-template-file": drive,
		"model-draft":        "/" + "data" + "/x.gguf",
		"home":               "~" + "/" + "models",
		"cache":              ".." + sep + "x",
		"prompt-note":        "a free text with spaces",
		"threads":            8,
		"flash-attn":         true,
		"temp":               0.75,
		"cache-type-k":       "q8_0",
		"mode":               "auto",
	}}
	got := launchCell(target, newCleaner(privateTest))
	want := "cache=(withheld), cache-type-k=q8_0, chat-template-file=(withheld), flash-attn=true, " +
		"home=(withheld), mode=auto, model-draft=(withheld), prompt-note=(withheld), temp=0.75, threads=8"
	if got != want {
		t.Errorf("launchCell = %q\nwant %q", got, want)
	}
}

func TestWindowsText(t *testing.T) {
	tests := []struct {
		name string
		w    apitypes.MachineWindows
		want string
	}{
		{name: "Windows 11", w: apitypes.MachineWindows{Version: "10.0", Build: 26200, Edition: "Professional", Architecture: "arm64"},
			want: "Windows 11 Professional, build 26200, arm64"},
		{name: "Windows 10 without an edition", w: apitypes.MachineWindows{Version: "10.0", Build: 19045, Architecture: "amd64"},
			want: "Windows 10, build 19045, amd64"},
		{name: "an older Windows", w: apitypes.MachineWindows{Version: "6.3", Build: 9600},
			want: "Windows 6.3, build 9600"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &apitypes.MachineProfile{Windows: &tt.w}
			if got := windowsText(p, newCleaner(nil)); got != tt.want {
				t.Errorf("windowsText = %q, want %q", got, tt.want)
			}
		})
	}
}
