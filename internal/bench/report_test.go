package bench

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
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
		OS:           apitypes.MachineOSWindows,
		Architecture: apitypes.MachineArchARM64,
		MemoryKind:   apitypes.MachineMemoryUnified,
		Device:       &apitypes.MachineDevice{Maker: "Example Maker", Model: "Book 16 AB1234", FirmwareVersion: "1.00"},
		GPU:          &apitypes.MachineGPU{Name: "NVIDIA Example GPU", DriverVersion: "618.03", MemoryShareBytes: 103079215104},
		Memory:       &apitypes.MachineMemory{VisibleBytes: 34359738368},
		Windows:      &apitypes.MachineWindows{Version: "10.0", Build: 26200, Edition: "Professional", Architecture: "arm64"},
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
				{Check: "spork.version", Title: "Spork version", Status: apitypes.DoctorOK, Summary: "Spork is version 0.4.0."},
				{Check: "memory.share", Title: "GPU memory share", Status: apitypes.DoctorWarn, Summary: "The GPU has a share of 96 GB."},
				{Check: "engines.copy", Title: "Engine copies", Status: apitypes.DoctorOK, Summary: "Each engine copy runs."},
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
		"Spork wrote this report on 2026-12-20 from what it knows of this machine. Spork sends it nowhere. It holds no user name, host name, serial number, or path.\n\n" +
		"| Fact | Value |\n" +
		"|---|---|\n" +
		"| Device | Example Maker Book 16 AB1234 |\n" +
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
		"- warn `memory.share`: The GPU has a share of 96 GB.\n"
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
	doctor.Groups[0].Findings[1].Summary = "Folder of quillon has a share of 96 GB."
	engines := reportEngines()
	engines.Engines[0].Version = "0.10.0 " + userPath
	engines.Engines[1].Version = "b6123 192.0.2.7"
	// A run of another machine: its product holds the host name.
	other := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	other.Machine = apitypes.BenchMachine{
		Maker: "Example Maker", Product: "Book 16 QUILLON-DESK", GPU: "NVIDIA Example GPU",
		DriverVersion: "618.03", OS: "windows", Arch: "arm64", MemoryKind: apitypes.MachineMemoryUnified,
	}

	got := RenderReport(ReportInput{
		Now:     reportNow,
		Profile: profile,
		Version: reportVersion,
		Engines: engines,
		Runs:    []ReportRun{{Run: run}, {Run: other}},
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
		strings.ToLower(macAddress), "192.0.2.7",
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
		"| Device | Not read |",
		"| Memory | Not read |",
		"| Engines | Not read |",
		"No benchmark results.",
		"Doctor did not run.",
	} {
		wantContains(t, got.Markdown, part)
	}
}

// TestReportLeavesOutADriverVersionOfAnEarlierRead checks a profile whose GPU
// facts come from an earlier read. The report states no driver version for the
// machine and for a run with such a profile. A run that read its own version
// keeps it.
func TestReportLeavesOutADriverVersionOfAnEarlierRead(t *testing.T) {
	profile := reportProfile()
	earlier := reportNow.Add(-time.Hour)
	profile.DevicesReadAt = &earlier

	late := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	late.Machine = machineOf(*profile)
	own := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	own.Machine = machineOf(*profile)
	own.Machine.DriverVersion = "617.01"

	got := RenderReport(ReportInput{Now: reportNow, Profile: profile, Version: reportVersion,
		Runs: []ReportRun{{Run: late}, {Run: own}}, Private: privateTest})

	for _, row := range []string{
		"| GPU | NVIDIA Example GPU |",
		"| Memory | 32 GB visible to Windows, 96 GB given to the GPU |",
		"| NVIDIA driver | " + notRead + " |",
	} {
		wantContains(t, got.Markdown, row)
	}
	if strings.Contains(got.Markdown, "618.03") {
		t.Errorf("the report holds the driver version of the earlier read:\n%s", got.Markdown)
	}
	query := formQuery(t, got.FormURL)
	if driver := query.Get("driver"); driver != notRead {
		t.Errorf("the driver field of the form = %q, want %q", driver, notRead)
	}
	if strings.Contains(query.Get("speeds"), "618.03") {
		t.Errorf("the form holds the driver version of the earlier read: %s", query.Get("speeds"))
	}

	lines := benchTable(t, got.Markdown)
	if len(lines) != 4 {
		t.Fatalf("the table has %d lines, want the head, the separator and two runs: %q", len(lines), lines)
	}
	if strings.Contains(lines[0], "| Machine |") {
		t.Errorf("the table marks a run of this machine as another one: %s", lines[0])
	}
	if !strings.HasSuffix(lines[2], "| "+notRecorded+" |") {
		t.Errorf("the run without a version ends with another cell: %s", lines[2])
	}
	if !strings.HasSuffix(lines[3], "| 617.01 |") {
		t.Errorf("the run with its own version lost it: %s", lines[3])
	}
}

// TestReportOnLinux checks the rows of a report made on Linux: the device, the
// memory and the system. The form keeps its field "windows" with the same
// value of the system.
func TestReportOnLinux(t *testing.T) {
	linux := version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "linux", Arch: "amd64"}
	gpu := &apitypes.MachineGPU{Name: "Example GPU 16", DriverVersion: "600.01", MemoryShareBytes: 17179869184}
	tower := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
		Device: &apitypes.MachineDevice{Maker: "Example Maker", Model: "Example Tower 1"},
		GPU:    gpu,
		Memory: &apitypes.MachineMemory{VisibleBytes: 68719476736},
		Linux:  &apitypes.MachineLinux{Distribution: "Ubuntu", Version: "24.04", Kernel: "6.8.0"},
	}
	wsl := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
		GPU:    gpu,
		Memory: &apitypes.MachineMemory{VisibleBytes: 25769803776},
		Linux:  &apitypes.MachineLinux{Distribution: "Ubuntu", Version: "24.04", Kernel: "5.15.167", WSL2: true},
	}
	bare := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, MemoryKind: apitypes.MachineMemoryDiscrete, GPU: gpu,
		Memory: &apitypes.MachineMemory{VisibleBytes: 68719476736},
	}
	// The words that a row with a device or a GPU must not hold.
	withDevice := []string{"Laptop", "| Device | Not read |", "given to the GPU", "amd64 |", "Windows", "linux/amd64"}
	tests := []struct {
		name    string
		profile *apitypes.MachineProfile
		rows    []string
		title   string
		windows string
		absent  []string
	}{
		{
			name: "x86-64 with a device and a discrete GPU", profile: tower,
			rows:    []string{"| Device | Example Maker Example Tower 1 |", "| Memory | 64 GB RAM, 16 GB GPU memory |", "| System | Linux, Ubuntu 24.04, kernel 6.8.0, x86-64 |", "| Spork | spork 0.4.0 (1a2b3c4, Linux, x86-64) |"},
			title:   "Device report: Example Maker Example Tower 1",
			windows: "Linux, Ubuntu 24.04, kernel 6.8.0, x86-64",
			absent:  withDevice,
		},
		{
			name: "WSL2 without a device", profile: wsl,
			rows:    []string{"| Device | Example GPU 16 |", "| Memory | 24 GB RAM in WSL2, 16 GB GPU memory |", "| System | Linux under WSL2, Ubuntu 24.04, kernel 5.15.167, x86-64 |", "| Spork | spork 0.4.0 (1a2b3c4, Linux, x86-64) |"},
			title:   "Device report: Example GPU 16",
			windows: "Linux under WSL2, Ubuntu 24.04, kernel 5.15.167, x86-64",
			absent:  withDevice,
		},
		{
			name: "a profile without Linux facts", profile: bare,
			rows:    []string{"| Device | Example GPU 16 |", "| System | Linux, x86-64 |", "| Spork | spork 0.4.0 (1a2b3c4, Linux, x86-64) |"},
			title:   "Device report: Example GPU 16",
			windows: "Linux, x86-64",
			absent:  withDevice,
		},
		{
			name: "no profile", profile: nil,
			rows:    []string{"| Device | Not read |", "| Memory | Not read |", "| System | Linux, x86-64 |", "| Spork | spork 0.4.0 (1a2b3c4, Linux, x86-64) |"},
			title:   "Device report: Not read",
			windows: "Linux, x86-64",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderReport(ReportInput{Now: reportNow, Profile: tt.profile, Version: linux, Engines: reportEngines(), Private: privateTest})
			for _, part := range tt.rows {
				wantContains(t, got.Markdown, part)
			}
			for _, part := range tt.absent {
				if strings.Contains(got.Markdown, part) {
					t.Errorf("the report holds %q:\n%s", part, got.Markdown)
				}
			}
			query := formQuery(t, got.FormURL)
			if v := query.Get("title"); v != tt.title {
				t.Errorf("the form title = %q, want %q", v, tt.title)
			}
			if v := query.Get("windows"); v != tt.windows {
				t.Errorf("the form field windows = %q, want %q", v, tt.windows)
			}
		})
	}
}

func TestMemoryTextByTheKindOfMemory(t *testing.T) {
	const gib = int64(1) << 30
	gpu := func(share int64) *apitypes.MachineGPU {
		return &apitypes.MachineGPU{Name: "Example GPU", MemoryShareBytes: share}
	}
	mem := func(visible int64) *apitypes.MachineMemory { return &apitypes.MachineMemory{VisibleBytes: visible} }
	tests := []struct {
		name   string
		p      *apitypes.MachineProfile
		osName string
		want   string
	}{
		{
			name: "unified on Windows", osName: "Windows", want: "32 GB visible to Windows, 96 GB given to the GPU",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryUnified, Memory: mem(32 * gib), GPU: gpu(96 * gib)},
		},
		{
			name: "unified on Linux", osName: "Linux", want: "32 GB visible to Linux, 96 GB given to the GPU",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryUnified, Memory: mem(32 * gib), GPU: gpu(96 * gib)},
		},
		{
			name: "discrete", osName: "Linux", want: "64 GB RAM, 16 GB GPU memory",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryDiscrete, Memory: mem(64 * gib), GPU: gpu(16 * gib)},
		},
		{
			name: "unknown", osName: "Linux", want: "64 GB RAM, 16 GB GPU memory",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryUnknown, Memory: mem(64 * gib), GPU: gpu(16 * gib)},
		},
		{
			name: "no kind", osName: "Linux", want: "64 GB RAM, 16 GB GPU memory",
			p: &apitypes.MachineProfile{Memory: mem(64 * gib), GPU: gpu(16 * gib)},
		},
		{
			name: "discrete under WSL2", osName: "Linux", want: "24 GB RAM in WSL2, 16 GB GPU memory",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryDiscrete, Memory: mem(24 * gib), GPU: gpu(16 * gib),
				Linux: &apitypes.MachineLinux{WSL2: true}},
		},
		{
			name: "discrete without RAM", osName: "Linux", want: "16 GB GPU memory",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryDiscrete, GPU: gpu(16 * gib)},
		},
		{
			name: "discrete without a GPU", osName: "Linux", want: "64 GB RAM",
			p: &apitypes.MachineProfile{MemoryKind: apitypes.MachineMemoryDiscrete, Memory: mem(64 * gib)},
		},
		{name: "no profile", osName: "Linux", want: "", p: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := memoryText(tt.p, tt.osName); got != tt.want {
				t.Errorf("memoryText = %q, want %q", got, tt.want)
			}
		})
	}
}

// tableCells counts the cells of a line of a table: the bars that end and
// separate them.
func tableCells(line string) int {
	return strings.Count(line, "|")
}

// benchTable returns the lines of the table of the runs of a report: the head,
// the separator and the rows, after the heading of the benchmark results.
func benchTable(t *testing.T, markdown string) []string {
	t.Helper()
	_, after, found := strings.Cut(markdown, "### Benchmark results\n")
	if !found {
		t.Fatalf("the report has no benchmark results:\n%s", markdown)
	}
	var lines []string
	for _, line := range strings.Split(after, "\n") {
		if strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "|---") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestReportMarksARunOfAnotherMachine(t *testing.T) {
	const gib = int64(1) << 30
	laptop := reportProfile()
	// The machine of the profile, as a run of this laptop records it.
	same := apitypes.BenchMachine{
		Maker: "Example Maker", Product: "Book 16 AB1234", GPU: "NVIDIA Example GPU", DriverVersion: "618.03",
		GPUMemoryShareBytes: 103079215104, OS: "windows", Arch: "arm64", WSL2: boolPointer(false),
		RAMBytes: 34359738368, MemoryKind: apitypes.MachineMemoryUnified,
	}
	tower := apitypes.BenchMachine{
		Maker: "Example Maker", Product: "Example Tower 1", GPU: "Example GPU 16", DriverVersion: "600.01",
		GPUMemoryShareBytes: 16 * gib, OS: "linux", Arch: "amd64", WSL2: boolPointer(false),
		RAMBytes: 64 * gib, MemoryKind: apitypes.MachineMemoryDiscrete,
	}
	underWSL := same
	underWSL.OS, underWSL.WSL2, underWSL.RAMBytes = "linux", boolPointer(true), 24*gib
	bare := apitypes.BenchMachine{DriverVersion: "618.03"}
	run := func(m apitypes.BenchMachine) ReportRun {
		r := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
		r.Machine = m
		return ReportRun{Run: r}
	}

	tests := []struct {
		name    string
		profile *apitypes.MachineProfile
		runs    []ReportRun
		cells   []string // cells that the rows must hold
		note    bool     // the table has a note
		column  bool     // the table has the column Machine
	}{
		{
			name: "a same run and a tower", profile: laptop,
			runs:   []ReportRun{run(same), run(tower)},
			cells:  []string{thisMachine, "Different machine. Device: Example Maker Example Tower 1; GPU: Example GPU 16; System: Linux, x86-64"},
			note:   true,
			column: true,
		},
		{
			name: "a same run and a WSL2 run", profile: laptop,
			runs:   []ReportRun{run(same), run(underWSL)},
			cells:  []string{thisMachine, "Different system or memory. System: Linux under WSL2, Arm64"},
			note:   true,
			column: true,
		},
		{
			name: "only same runs", profile: laptop,
			runs: []ReportRun{run(same), run(same)},
		},
		{
			name: "a run without a product and a GPU in a marked table", profile: laptop,
			runs:   []ReportRun{run(tower), run(bare)},
			cells:  []string{notRecorded},
			note:   true,
			column: true,
		},
		{
			name: "no profile and two different runs", profile: nil,
			runs:   []ReportRun{run(same), run(tower)},
			cells:  []string{firstResultsKind, "Different machine. Device: Example Maker Example Tower 1"},
			note:   true,
			column: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderReport(ReportInput{Now: reportNow, Profile: tt.profile, Version: reportVersion, Runs: tt.runs, Private: privateTest})
			if has := strings.Contains(got.Markdown, otherRunsNote) || strings.Contains(got.Markdown, otherRunsUnread); has != tt.note {
				t.Errorf("the note is %v, want %v:\n%s", has, tt.note, got.Markdown)
			}
			lines := benchTable(t, got.Markdown)
			head := lines[0]
			if has := strings.Contains(head, "| Machine |"); has != tt.column {
				t.Errorf("the column Machine is %v, want %v: %s", has, tt.column, head)
			}
			for _, line := range lines {
				if tableCells(line) != tableCells(head) {
					t.Errorf("the line has %d bars, the head has %d: %s", tableCells(line), tableCells(head), line)
				}
			}
			for _, cell := range tt.cells {
				wantContains(t, got.Markdown, "| 2026-12-19 | "+cell)
			}
		})
	}
}

// boolPointer returns a pointer to v, for a field that is nil when unknown.
func boolPointer(v bool) *bool { return &v }

func TestDoctorPartSaysWhatDoctorFound(t *testing.T) {
	doctor := &apitypes.DoctorReport{
		Grade: apitypes.DoctorGradeC, GradeReason: "Some checks need a look.",
		Groups: []apitypes.DoctorGroup{{ID: "g", Title: "Group", Findings: []apitypes.DoctorFinding{
			{Check: "memory.share", Title: "The memory share of the GPU", Status: apitypes.DoctorWarn,
				Summary: "The GPU has a share of 96 GB.", Explanation: "Not in the report.", Evidence: []apitypes.DoctorEvidence{{Label: "x", Value: "Evidence not in the report"}}},
			{Check: "engine.example", Title: "The example engine", Status: apitypes.DoctorFail,
				Summary: "Example engine cannot run."},
			{Check: "spork.info", Title: "Example title", Status: apitypes.DoctorInfo, Summary: "Spork has no reader here."},
			{Check: "example.empty", Title: "Example title", Status: apitypes.DoctorWarn},
			{Check: "env.ports", Title: "Other programs on the ports", Status: apitypes.DoctorInfo,
				Summary: "Other programs hold watched ports: examplesrv, otherprog."},
			{Check: "env.ports", Title: "Other programs on the ports", Status: apitypes.DoctorOK,
				Summary: "No other program holds a port of Spork."},
			{Check: "device.wifi", Title: "The network adapters work", Status: apitypes.DoctorWarn,
				Summary: "A network adapter reports a problem: Example Adapter 1."},
			{Check: "engine.path", Title: "The path", Status: apitypes.DoctorWarn,
				Summary: "Example engine cannot run: /usr/lib/example/libexample.so.1 is missing."},
			{Check: "network.example", Title: "The address", Status: apitypes.DoctorWarn,
				Summary: "Spork reached 192.0.2.7 on the network."},
		}}},
	}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Doctor: doctor, Private: privateTest})
	for _, part := range []string{
		"- warn `memory.share`: The GPU has a share of 96 GB.",
		"- fail `engine.example`: Example engine cannot run.",
		"- info `spork.info`: Spork has no reader here.",
		"- warn `example.empty`: Example title",
		"- info `env.ports`: Other programs hold watched ports.",
		"- warn `device.wifi`: A network adapter reports a problem.",
		"- warn `engine.path`: (withheld)",
		"- warn `network.example`: (withheld)",
	} {
		wantContains(t, got.Markdown, part)
	}
	for _, bad := range []string{"Example Adapter 1", "examplesrv", "otherprog", "libexample", "192.0.2.7", "Evidence not in the report", "Not in the report", "ok `env.ports`"} {
		if strings.Contains(got.Markdown, bad) {
			t.Errorf("the Doctor part holds %q:\n%s", bad, got.Markdown)
		}
	}
}

func TestPrivateWordsOfAHostNameWithDots(t *testing.T) {
	tests := []struct {
		name string
		host string
		want []string
	}{
		{name: "a dotted host name", host: "quillon-desk.example.lan", want: []string{"quillon-desk.example.lan", "quillon-desk", "example.lan"}},
		{name: "a host name of .local", host: "quillon-desk.local", want: []string{"quillon-desk.local", "quillon-desk"}},
		{name: "an address as the host name", host: "192.0.2.7", want: []string{"192.0.2.7"}},
		{name: "a short form of digits", host: "7.example.lan", want: []string{"7.example.lan", "example.lan"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := Sources{Hostname: func() (string, error) { return tt.host, nil }}
			if got := PrivateWordsFrom(src); !slices.Equal(got, tt.want) {
				t.Errorf("PrivateWordsFrom = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderReportWithholdsTheShortHostName(t *testing.T) {
	src := Sources{Hostname: func() (string, error) { return "quillon-desk.example.lan", nil }}
	run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
	run.Target.ModelName = "finetune of quillon-desk"
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Private: PrivateWordsFrom(src), Runs: []ReportRun{{Run: run}}})
	query, err := url.QueryUnescape(got.FormURL)
	if err != nil {
		t.Fatalf("unescape the form address: %v", err)
	}
	for _, part := range []string{"quillon-desk", "example.lan"} {
		if strings.Contains(got.Markdown, part) {
			t.Errorf("the Markdown holds %q:\n%s", part, got.Markdown)
		}
		if strings.Contains(query, part) {
			t.Errorf("the form address holds %q: %s", part, got.FormURL)
		}
	}
	wantContains(t, got.Markdown, withheld)
}

// TestStrictFieldsKeepTheirForm checks the fields that Spork reads from the
// system. A kernel release of four parts with a suffix shows, because it is
// the form of WSL2. A text that holds an address does not show, in any field.
func TestStrictFieldsKeepTheirForm(t *testing.T) {
	c := newCleaner(privateTest)
	tests := []struct {
		name  string
		in    string
		forms []*regexp.Regexp
		want  string
	}{
		{name: "a WSL2 kernel release shows", in: "6.6.87.2-microsoft-standard-WSL2", forms: kernelForms, want: "6.6.87.2-microsoft-standard-WSL2"},
		{name: "a kernel release of three parts shows", in: "6.8.0", forms: kernelForms, want: "6.8.0"},
		{name: "a bare kernel of four parts is an address", in: "192.0.2.7", forms: kernelForms, want: withheld},
		{name: "a kernel with an address does not show", in: "host:192.0.2.7", forms: kernelForms, want: withheld},
		{name: "a kernel with a private word does not show", in: "6.6.87.2-quillon", forms: kernelForms, want: withheld},
		{name: "a driver of three numbers shows", in: "580.95.05", forms: driverForms, want: "580.95.05"},
		{name: "a driver of four numbers is an address", in: "192.0.2.7", forms: driverForms, want: withheld},
		{name: "an engine build shows", in: "b13595", forms: engineVersionForms, want: "b13595"},
		{name: "an engine version of three parts shows", in: "0.10.0", forms: engineVersionForms, want: "0.10.0"},
		{name: "an engine version with an address does not show", in: "host:192.0.2.7", forms: engineVersionForms, want: withheld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.strictText(tt.in, tt.forms); got != tt.want {
				t.Errorf("strictText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	// The kernel of a WSL2 machine reaches the report, in its row.
	p := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
		Linux: &apitypes.MachineLinux{Distribution: "Ubuntu", Version: "24.04", Kernel: "6.6.87.2-microsoft-standard-WSL2", WSL2: true},
	}
	linux := version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "linux", Arch: "amd64"}
	got := RenderReport(ReportInput{Now: reportNow, Profile: p, Version: linux, Private: privateTest})
	wantContains(t, got.Markdown, "kernel 6.6.87.2-microsoft-standard-WSL2")
}

// TestDoctorCutsOnlyTheListingSummaries checks the two summaries that list
// programs or adapters. Only their listing form is cut. The drift test reads
// the check of the Doctor package, so the prefixes cannot drift apart.
func TestDoctorCutsOnlyTheListingSummaries(t *testing.T) {
	src := func(name string) string {
		raw, err := os.ReadFile(filepath.Join("..", "doctor", name))
		if err != nil {
			t.Fatalf("read the check: %v", err)
		}
		return string(raw)
	}
	env, device := src("checks_env.go"), src("checks_device.go")
	for _, part := range []struct{ text, want string }{
		{env, `"` + portsListPrefix + `"`},
		{device, `"A network adapter reports a problem: "`},
		{device, `"%d network adapters report a problem: %s."`},
	} {
		if !strings.Contains(part.text, part.want) {
			t.Errorf("the check does not hold %s: the prefix drifted", part.want)
		}
	}

	tests := []struct {
		name    string
		check   string
		summary string
		want    string
	}{
		{name: "env.ports lists programs", check: "env.ports",
			summary: "Other programs hold watched ports: examplesrv, otherprog.", want: "Other programs hold watched ports."},
		{name: "env.ports on Linux keeps its reason", check: "env.ports",
			summary: "Not checked: this check reads the table of ports of Windows, and this system is not Windows.",
			want:    "Not checked: this check reads the table of ports of Windows, and this system is not Windows."},
		{name: "device.wifi lists one adapter", check: "device.wifi",
			summary: "A network adapter reports a problem: Example Adapter 1.", want: "A network adapter reports a problem."},
		{name: "device.wifi lists more adapters", check: "device.wifi",
			summary: "2 network adapters report a problem: Example Adapter 1; Example Adapter 2.", want: "2 network adapters report a problem."},
		{name: "device.wifi has no adapter to list", check: "device.wifi",
			summary: "No network adapter reports a problem.", want: "No network adapter reports a problem."},
	}
	c := newCleaner(privateTest)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := findingText(apitypes.DoctorFinding{Check: tt.check, Title: "Title", Summary: tt.summary}, c)
			if got != tt.want {
				t.Errorf("findingText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTheReportLinkFillsTheForm(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE", DeviceFormTemplate))
	if err != nil {
		t.Fatalf("read the form: %v", err)
	}
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^    id: (\S+)$`).FindAllStringSubmatch(string(raw), -1) {
		ids[m[1]] = true
	}
	if len(ids) == 0 {
		t.Fatal("the form has no field ID")
	}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: reportProfile(),
		Engines: reportEngines(), Doctor: reportDoctor(), Runs: []ReportRun{{Run: reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))}}})
	if !got.FormComplete {
		t.Fatal("the report of the test is too long for the link")
	}
	for key := range formQuery(t, got.FormURL) {
		if key == "template" || key == "title" {
			continue
		}
		if !ids[key] {
			t.Errorf("the link fills %q, which is no field ID of the form", key)
		}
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
	wantContains(t, got.Markdown, "| Device | Example Maker Example Laptop 14 |")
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
		{name: "a price is no variable", in: "$" + "5", want: "$" + "5"},
		{name: "a unit with a slash", in: "tokens/s", want: "tokens/s"},
		{name: "a short unit with a slash", in: "n/a", want: "n/a"},
		{name: "a version", in: "0.10.0", want: "0.10.0"},
		{name: "an IPv4 address", in: "192.0.2.7", want: withheld},
		{name: "an IPv4 address with a port", in: "192.0.2.7:8080", want: withheld},
		{name: "an IPv6 address with a port", in: "[2001:db8::1]:8080", want: withheld},
		{name: "an address in a setting", in: "host=192.0.2.7", want: withheld},
		{name: "an IPv6 address", in: "fe80::1", want: withheld},
		{name: "an IPv4 address of a documentation range", in: "198.51.100.5", want: withheld},
		{name: "an address in a model name, before a colon", in: "Example 8B on 192.0.2.7: test", want: withheld},
		{name: "an address after a user name", in: "root@192.0.2.7", want: withheld},
		{name: "an address after a host label", in: "host:192.0.2.7", want: withheld},
		{name: "an address after an underscore", in: "vm_192.0.2.7", want: withheld},
		{name: "an address after a dash", in: "model-192.0.2.7", want: withheld},
		{name: "a four-part version is withheld, as an address", in: "1.2.3.4", want: withheld},
		{name: "a version with a v", in: "v0.10.0", want: "v0.10.0"},
		{name: "an engine name with a version", in: "Basalt 0.10.0", want: "Basalt 0.10.0"},
		{name: "a driver version with two decimals", in: "610.88", want: "610.88"},
		{name: "a build of llama.cpp", in: "b13595", want: "b13595"},
		{name: "a version of three parts", in: "1.2.3", want: "1.2.3"},
		{name: "a URL with an address and a port", in: "http://192.0.2.7:8765/", want: withheld},
		{name: "a mail address", in: "user@example.com", want: withheld},
		{name: "a version of three numbers", in: "580.95.05", want: "580.95.05"},
		{name: "a version with two numbers", in: "24.04", want: "24.04"},
		{name: "a time without seconds", in: "12:30", want: "12:30"},
		{name: "a time with seconds", in: "12:30:05", want: "12:30:05"},
		{name: "a speed with two decimals", in: "610.88", want: "610.88"},
		{name: "a driver version", in: "621.12", want: "621.12"},
		{name: "a version of three numbers, with a zero and a six", in: "6.6.87", want: "6.6.87"},
		{name: "a date", in: "2026-12-22", want: "2026-12-22"},
		{name: "a tag", in: "v0.5.0", want: "v0.5.0"},
		{name: "a count with separators", in: "1,048,576", want: "1,048,576"},
		{name: "a delayed variable", in: "!" + "NAME" + "!", want: withheld},
		{name: "a variable with a name in parentheses", in: "%" + "ProgramFiles(x86)" + "%", want: withheld},
		{name: "a home folder of a named user", in: "~" + "name" + "/models", want: withheld},
		{name: "a home folder of a named user after an equals sign", in: "path=~" + "demo_1.x" + "/models", want: withheld},
		{name: "a variable with a substring", in: "%" + "NAME:~0,3" + "%", want: withheld},
		{name: "two percent signs with a space: a rate", in: "50% to 60%", want: "50% to 60%"},
		{name: "a slash after a percent sign: the rule of paths withholds it, as before", in: "10%/20%", want: withheld},
		{name: "a speed with a tilde", in: "~110 tok/s", want: "~110 tok/s"},
		{name: "a count with a tilde and a slash", in: "~110/s", want: "~110/s"},
		{name: "two exclamation marks with spaces", in: "Done! Really! ok", want: "Done! Really! ok"},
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

// pathRules names each rule that marks a value as a path, a MAC address, a
// variable or a key. The test checks each rule on its own.
func pathRules() map[string]func(string) bool {
	return map[string]func(string) bool{
		"separator":   func(s string) bool { return strings.Contains(s, `\`) },
		"drive":       drivePattern.MatchString,
		"driveIn":     driveInPattern.MatchString,
		"rooted":      rootedPattern.MatchString,
		"rootedIn":    rootedInPattern.MatchString,
		"doubleSlash": doubleSlashPattern.MatchString,
		"envVar":      envVarPattern.MatchString,
		"delayedVar":  delayedVarPattern.MatchString,
		"userHome":    userHomePattern.MatchString,
		"shellVar":    shellVarPattern.MatchString,
		"mac":         macPattern.MatchString,
		"email":       emailPattern.MatchString,
		"network":     holdsNetworkAddress,
		"key":         looksLikeKey,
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
		{name: "a mail address", in: "user@example.com", want: []string{"email"}},
		{name: "an IPv4 address", in: "192.0.2.7", want: []string{"network"}},
		{name: "an IPv4 address with a port", in: "192.0.2.7:8080", want: []string{"network"}},
		{name: "a path after a variable", in: "$" + "HOME" + "/models/x", want: []string{"shellVar"}},
		{name: "a path after a variable in braces", in: "$" + "{HOME}" + "/models/x", want: []string{"shellVar", "rootedIn"}},
		{name: "a variable of PowerShell", in: "$" + "env:EXAMPLE", want: []string{"shellVar"}},
		{name: "a path after a command", in: "$" + "(pwd)" + "/x", want: []string{"shellVar", "rootedIn"}},
		{name: "a key without a prefix", in: mixedRun, want: []string{"key"}},
		{name: "a delayed variable", in: "!" + "NAME" + "!", want: []string{"delayedVar"}},
		{name: "a variable with a parenthesis", in: "%" + "ProgramFiles(x86)" + "%", want: []string{"envVar"}},
		{name: "a home folder of a named user", in: "~" + "name" + "/models", want: []string{"userHome"}},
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

// invented keys, built from pieces, so that no literal of a key form stands in
// the source.
var (
	mixedRun = strings.Repeat("aB3d", 6)
	hubKey   = "hf" + "_" + mixedRun
	apiKey   = "sk" + "-proj-" + mixedRun
	sporkKey = "spork" + "_" + strings.Repeat("aB3d", 5) + "-" + strings.Repeat("Zy9", 7)
)

// TestCleanerWithholdsAKey checks the rule for a text that looks like a key,
// and the names, versions and checksums that must pass it.
func TestCleanerWithholdsAKey(t *testing.T) {
	c := newCleaner(privateTest)
	tests := []struct {
		name, in string
		withheld bool
	}{
		{name: "a key of a model hub", in: hubKey, withheld: true},
		{name: "a key of an API", in: apiKey, withheld: true},
		{name: "a key of the gateway", in: sporkKey, withheld: true},
		{name: "a key without a prefix", in: mixedRun, withheld: true},
		{name: "a key in a model name", in: "Example 7B " + mixedRun, withheld: true},
		{name: "a key after an equals sign", in: "token=" + hubKey, withheld: true},
		{name: "a model name", in: "Qwen4-35B-A3B-NVFP4"},
		{name: "a model name with spaces", in: "Muse Glimmer 1.5 30B NVFP4"},
		{name: "a model name with a quantization", in: "Qwen4 35B-A3B Q4_K_M"},
		{name: "a long model name of one case", in: "deepseekcoder33binstruct"},
		{name: "a long model name of two cases", in: "DeepSeekR1DistillQwen32B"},
		{name: "a long model name with many numbers", in: "Qwen3VL235BA22BInstructFP8"},
		{name: "a short model name with many numbers", in: "Qwen3VL235BA22BFP8"},
		{name: "a long model name with one number", in: "QwenNextCoderMoEFP8BaseGPU"},
		{name: "a name of a model class", in: "Qwen2AudioForConditionalGeneration"},
		{name: "a model name that starts like a key", in: "hf_example_model_7b"},
		{name: "another model name that starts like a key", in: "sk-example-model-7b"},
		{name: "a driver version", in: "621.12"},
		{name: "a build of llama.cpp", in: "b13595"},
		{name: "a development version of vLLM", in: "0.11.2.dev278+gdbc3d9991"},
		{name: "the version of Spork", in: "spork 0.4.0 (1a2b3c4, windows/arm64)"},
		{name: "a commit ID", in: strings.Repeat("1a2b3c4d5e", 4)},
		{name: "a SHA-256 checksum", in: strings.Repeat("0123456789abcdef", 4)},
		{name: "a SHA-256 checksum in big letters", in: strings.Repeat("0123456789ABCDEF", 4)},
		{name: "a suite", in: "spork-bench-1"},
		{name: "a key without a prefix, one digit", in: "aBcDeFgH" + "iJkLmNoP" + "qRsTuVw" + "1", withheld: true},
		{name: "a standard base64 key in short runs", in: "aB3dE+" + "fG4hJ/" + "kL5mN+" + "pQ6rS/" + "tU7vW+" + "xY8zA/", withheld: true},
		{name: "a long model name near the limit", in: "DeepSeekV3MoEForCausalLMFP8"},
		{name: "a long model name with a slash", in: "ExampleOrg/ExampleNano30BA3BInstructFP8v2"},
		{name: "a known limit: a key that a dash splits", in: strings.Repeat("aB3dEf-", 6)},
		{name: "a known limit: a run of letters of both cases without a digit", in: strings.Repeat("aBcD", 8)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.in
			if tt.withheld {
				want = withheld
			}
			if got := c.text(tt.in); got != want {
				t.Errorf("text(%q) = %q, want %q", tt.in, got, want)
			}
		})
	}
}

// TestLaunchSettingWithholdsAShortKey checks the stricter rule for the value
// of a launch setting.
func TestLaunchSettingWithholdsAShortKey(t *testing.T) {
	c := newCleaner(privateTest)
	tests := []struct {
		name     string
		value    any
		withheld bool
	}{
		{name: "16 small letters and digits", value: strings.Repeat("ab3d", 4), withheld: true},
		{name: "16 letters of two cases and digits", value: strings.Repeat("aB3d", 4), withheld: true},
		{name: "32 hexadecimal digits", value: strings.Repeat("0123456789abcdef", 2), withheld: true},
		{name: "15 letters and digits", value: strings.Repeat("ab3", 5)},
		{name: "a count", value: 1048576},
		{name: "a long decimal number", value: "0.1234567890123456789"},
		{name: "a model ID", value: "demo-mirepoix-9b"},
		{name: "a cache type", value: "q8_0"},
		{name: "a long word", value: "conversationalmode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := fmt.Sprintf("example=%v", tt.value)
			if tt.withheld {
				want = "example=" + withheld
			}
			if got := launchSetting("example", tt.value, c); got != want {
				t.Errorf("launchSetting = %q, want %q", got, want)
			}
		})
	}
}

// TestTheReportExplainsWithheld: a host name that is a common word withholds
// that word everywhere, and the report then says what the mark means. A report
// that withholds nothing has no such line.
func TestTheReportExplainsWithheld(t *testing.T) {
	linux := version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "linux", Arch: "amd64"}
	profile := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
		Linux: &apitypes.MachineLinux{Distribution: "Ubuntu", Version: "24.04", Kernel: "6.8.0"},
	}
	src := Sources{Hostname: func() (string, error) { return "ubuntu", nil }}
	got := RenderReport(ReportInput{Now: reportNow, Profile: profile, Version: linux, Private: PrivateWordsFrom(src)})
	wantContains(t, got.Markdown, "| System | Linux, (withheld) 24.04, kernel 6.8.0, x86-64 |")
	wantContains(t, got.Markdown, "or path.\n\n"+withheldNote+"\n\n| Fact | Value |")

	clean := RenderReport(ReportInput{Now: reportNow, Profile: profile, Version: linux, Private: privateTest})
	if strings.Contains(clean.Markdown, withheld) {
		t.Errorf("a report that withholds nothing holds the mark:\n%s", clean.Markdown)
	}
}

// TestTheReportShowsTheVersionsOfAMachine: the kernel, the driver and the
// engine versions of a machine reach the report through every rule.
func TestTheReportShowsTheVersionsOfAMachine(t *testing.T) {
	profile := &apitypes.MachineProfile{
		OS: apitypes.MachineOSLinux, Architecture: apitypes.MachineArchAMD64, MemoryKind: apitypes.MachineMemoryDiscrete,
		GPU:   &apitypes.MachineGPU{Name: "Example GPU 16", DriverVersion: "621.12", MemoryShareBytes: 17179869184},
		Linux: &apitypes.MachineLinux{Distribution: "Ubuntu", Version: "24.04", Kernel: "6.6.87.2-microsoft-standard-WSL2", WSL2: true},
	}
	engines := &apitypes.EnginesResponse{Engines: []apitypes.Engine{
		{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Version: "0.10.0"},
		{ID: "llamacpp", Name: "llama.cpp", State: apitypes.EngineStateWorking, Version: "b13595"},
		{ID: "vllm", Name: "vLLM", State: apitypes.EngineStateWorking, Version: "0.11.2.dev278+gdbc3d9991"},
	}}
	linux := version.Info{Version: "0.4.0", Commit: "1a2b3c4d5e6f", OS: "linux", Arch: "amd64"}
	got := RenderReport(ReportInput{Now: reportNow, Profile: profile, Version: linux, Engines: engines, Private: privateTest})
	for _, row := range []string{
		"| NVIDIA driver | 621.12 |",
		"| System | Linux under WSL2, Ubuntu 24.04, kernel 6.6.87.2-microsoft-standard-WSL2, x86-64 |",
		"| Spork | spork 0.4.0 (1a2b3c4, Linux, x86-64) |",
		"| Engines | Basalt 0.10.0, llama.cpp b13595, vLLM 0.11.2.dev278+gdbc3d9991 |",
	} {
		wantContains(t, got.Markdown, row)
	}
}

// gatewayKey is a gateway key of Spork, invented, in the form that the key rule
// must withhold. Its body holds runs of 14, 14 and 13 letters and digits, so no
// run reaches 16, and only the exact form of the gateway key catches it. It is
// built from parts at run time.
var gatewayKey = func() string {
	run14 := "aB3dEf5gHi7jKl"
	run13 := "Mn9pQr2sTu4vW"
	return "spork" + "_" + run14 + "-" + run14 + "-" + run13
}()

// TestCleanerWithholdsAGatewayKey checks the exact form of a gateway key of
// Spork: the prefix and 43 characters, alone and inside a longer text.
func TestCleanerWithholdsAGatewayKey(t *testing.T) {
	if got := len(gatewayKey) - len("spork_"); got != 43 {
		t.Fatalf("the body of the invented key has %d characters, want 43", got)
	}
	c := newCleaner(privateTest)
	tests := []struct{ name, in string }{
		{name: "a gateway key alone", in: gatewayKey},
		{name: "a gateway key in a model name", in: "Example 7B " + gatewayKey},
		{name: "a gateway key after an equals sign", in: "token=" + gatewayKey},
		{name: "a gateway key after an underscore", in: "my_" + gatewayKey},
		{name: "a gateway key after a letter", in: "x" + gatewayKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := c.text(tt.in); got != withheld {
				t.Errorf("text(%q) = %q, want %q", tt.in, got, withheld)
			}
		})
	}
}

// TestCleanerWithholdsEachKeyPrefix gives each known prefix of the key rule its
// own case. The body is 16 letters, so only the prefix rule can catch it: no run
// reaches the 24 of the long-run rule, and no body has digits. Each value is
// built from a prefix and the body at run time. A prefix with anywhere false
// counts only at the start of a word (D1535).
func TestCleanerWithholdsEachKeyPrefix(t *testing.T) {
	c := newCleaner(privateTest)
	body := strings.Repeat("qWeR", 4)
	tests := []struct {
		name, prefix string
		anywhere     bool
	}{
		{"a key of a model hub", "hf" + "_", true},
		{"an API key", "sk" + "-", false},
		{"a key of GitHub, prefix ghp", "gh" + "p_", true},
		{"a key of GitHub, prefix gho", "gh" + "o_", true},
		{"a key of GitHub, prefix ghr", "gh" + "r_", true},
		{"a key of GitHub, prefix ghs", "gh" + "s_", true},
		{"a key of GitHub, prefix ghu", "gh" + "u_", true},
		{"a personal token of GitHub", "github" + "_pat" + "_", true},
		{"a token of GitLab", "glpat" + "-", true},
		{"a key of NVIDIA", "nvapi" + "-", true},
		{"a token of Slack, prefix xoxa", "xox" + "a-", true},
		{"a token of Slack, prefix xoxb", "xox" + "b-", true},
		{"a token of Slack, prefix xoxp", "xox" + "p-", true},
		{"a token of Slack, prefix xoxr", "xox" + "r-", true},
		{"a token of Slack, prefix xoxs", "xox" + "s-", true},
		{"an access key of AWS", "AK" + "IA", false},
		{"a key of Google", "AI" + "za", true},
		{"a token of a JSON web token", "ey" + "J", false},
		{"a key of Spork, short body", "spork" + "_", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := tt.prefix + body
			if got := c.text(in); got != withheld {
				t.Errorf("text(prefix %q + body) = %q, want %q", tt.prefix, got, withheld)
			}
			if got := c.text("Example 7B " + in); got != withheld {
				t.Errorf("text(in a longer text) = %q, want %q", got, withheld)
			}
			if got := c.text("my_" + in); got != withheld {
				t.Errorf("text(after an underscore) = %q, want %q", got, withheld)
			}
			if got := c.text("my-" + in); got != withheld {
				t.Errorf("text(after a dash) = %q, want %q", got, withheld)
			}
			// A letter before the prefix: the prefixes that can end a word show,
			// unless they count after a letter (D1535).
			after := "x" + in
			want := after
			if tt.anywhere {
				want = withheld
			}
			if got := c.text(after); got != want {
				t.Errorf("text(after a letter) = %q, want %q", got, want)
			}
		})
	}
	// "sk-" ends the word "disk", so a long word after it must show.
	if got := c.text("disk-" + "conversationalmode"); got != "disk-conversationalmode" {
		t.Errorf("text(disk-conversationalmode) = %q, want it to show", got)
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
	want := []string{"QUILLON-DESK", `QUILLON` + sep + "quillon", "QUILLON", "quillon", "Quill Onson", "Quill", "Onson"}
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
	want := []string{`QUILLON` + sep + "quillon", "QUILLON", "quillon", "Quill Onson", "Quill", "Onson"}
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

// TestLaunchSettingWritesANumberWithoutAnExponent: a saved run gives each number
// as a float64, and a count of it has no exponent in the report.
func TestLaunchSettingWritesANumberWithoutAnExponent(t *testing.T) {
	c := newCleaner(privateTest)
	var saved map[string]any
	if err := json.Unmarshal([]byte(`{"example": 1048576}`), &saved); err != nil {
		t.Fatalf("decode the saved run: %v", err)
	}
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{name: "a float64 count", value: float64(1048576), want: "example=1048576"},
		{name: "an int64 count", value: int64(1048576), want: "example=1048576"},
		{name: "a float64 of a small count", value: float64(8), want: "example=8"},
		{name: "a fraction", value: 0.75, want: "example=0.75"},
		{name: "a small fraction", value: 0.00001, want: "example=0.00001"},
		{name: "a count of a saved run", value: saved["example"], want: "example=1048576"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := launchSetting("example", tt.value, c); got != tt.want {
				t.Errorf("launchSetting = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTheKeyRuleOnRandomText measures the share of random texts that pass the
// key rule. The seed is fixed, so the shares do not change between runs. The
// share of the rule of digit groups alone shows what changesOften adds (D1535).
func TestTheKeyRuleOnRandomText(t *testing.T) {
	const samples = 10000
	rng := rand.New(rand.NewPCG(535, 535))
	letters := smallLetters + bigLetters + digits
	base62 := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = letters[rng.IntN(len(letters))]
		}
		return string(b)
	}
	standard := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.IntN(256))
		}
		return base64.StdEncoding.EncodeToString(b)
	}
	urlSafe := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.IntN(256))
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	prefixed := func(n int) string {
		return "hf_" + urlSafe(n)
	}
	digitGroupsAlone := func(s string) bool {
		return slices.ContainsFunc(alnumRunPattern.FindAllString(s, -1), func(run string) bool {
			return len(run) >= keyRunLength && hasDigitGroups(run)
		})
	}
	tests := []struct {
		name string
		gen  func(int) string
		n    int
		most float64 // the largest share in percent that may pass
	}{
		{"base62 of 24 characters", base62, 24, 12},
		{"base62 of 28 characters", base62, 28, 9},
		{"base62 of 32 characters", base62, 32, 7},
		{"base62 of 40 characters", base62, 40, 5},
		{"base62 of 48 characters", base62, 48, 4},
		{"base62 of 64 characters", base62, 64, 4},
		{"base64 of 24 bytes", standard, 24, 6},
		{"base64 of 32 bytes", standard, 32, 4.5},
		{"base64 of 48 bytes", standard, 48, 2.5},
		{"base64url of 32 bytes, no padding", urlSafe, 32, 31.5},
		{"base64url of 48 bytes, no padding", urlSafe, 48, 13},
		{"a prefix hf_ and a base64url body of 32 bytes", prefixed, 32, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			alone, all := 0, 0
			for range samples {
				s := tt.gen(tt.n)
				if !digitGroupsAlone(s) {
					alone++
				}
				if !looksLikeKey(s) {
					all++
				}
			}
			aloneShare := 100 * float64(alone) / samples
			share := 100 * float64(all) / samples
			t.Logf("%.1f%% pass the rule of digit groups alone, %.1f%% pass the whole rule", aloneShare, share)
			if share > tt.most {
				t.Errorf("%.1f%% of the random texts pass, want at most %.1f%%", share, tt.most)
			}
			if aloneShare < 12 {
				t.Errorf("%.1f%% pass the rule of digit groups alone, want at least 12%%: the sample is wrong", aloneShare)
			}
		})
	}
}

// dataPath is a path of the tests. It holds no private word.
var dataPath = "/" + "data" + "/x.gguf"

// longDoctor is a Doctor report of n findings that need a look.
func longDoctor(n int) *apitypes.DoctorReport {
	doctor := &apitypes.DoctorReport{Grade: apitypes.DoctorGradeC, GradeReason: "Many checks need a look."}
	for range n {
		doctor.Groups = append(doctor.Groups, apitypes.DoctorGroup{ID: "g", Findings: []apitypes.DoctorFinding{{
			Check: "example.check", Title: "Example check title", Status: apitypes.DoctorWarn,
		}}})
	}
	return doctor
}

// privateDevice is the profile of reportProfile with a private word in the
// model of the device.
func privateDevice() *apitypes.MachineProfile {
	p := reportProfile()
	p.Device.Model = "Book quillon 16"
	return p
}

// TestTheFormExplainsWithheld: a form field that holds the mark gets the
// explanation once, after the benchmark results or after the Doctor findings.
func TestTheFormExplainsWithheld(t *testing.T) {
	pathRun := func() ReportRun {
		run := reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))
		run.Target.LaunchSettings = map[string]any{"model-draft": dataPath}
		return ReportRun{Run: run}
	}
	pathDoctor := func() *apitypes.DoctorReport {
		doctor := reportDoctor()
		doctor.Groups[0].Findings[1].Summary = "The model is at " + dataPath + "."
		return doctor
	}
	t.Run("a launch setting that is a path", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: reportProfile(),
			Doctor: reportDoctor(), Runs: []ReportRun{pathRun()}, Private: privateTest})
		query := formQuery(t, got.FormURL)
		if !strings.HasSuffix(query.Get("speeds"), "\n\n"+withheldNote) {
			t.Errorf("speeds = %q, want it to end with the explanation", query.Get("speeds"))
		}
		if strings.Contains(query.Get("doctor"), withheldNote) {
			t.Errorf("doctor holds the explanation: %q", query.Get("doctor"))
		}
	})
	t.Run("a Doctor summary with a path", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: reportProfile(),
			Doctor: pathDoctor(), Private: privateTest})
		query := formQuery(t, got.FormURL)
		if !strings.HasSuffix(query.Get("doctor"), "\n\n"+withheldNote) {
			t.Errorf("doctor = %q, want it to end with the explanation", query.Get("doctor"))
		}
		if strings.Contains(query.Get("speeds"), withheldNote) {
			t.Errorf("speeds holds the explanation: %q", query.Get("speeds"))
		}
	})
	t.Run("both the launch setting and the Doctor summary", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: reportProfile(),
			Doctor: pathDoctor(), Runs: []ReportRun{pathRun()}, Private: privateTest})
		query := formQuery(t, got.FormURL)
		if !strings.HasSuffix(query.Get("speeds"), "\n\n"+withheldNote) {
			t.Errorf("speeds = %q, want it to end with the explanation", query.Get("speeds"))
		}
		if n := strings.Count(got.FormURL, url.QueryEscape(withheldNote)); n != 1 {
			t.Errorf("the explanation stands %d times in the address, want once", n)
		}
	})
	t.Run("only the model of the device holds a private word", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: privateDevice(),
			Doctor: reportDoctor(), Private: privateTest})
		query := formQuery(t, got.FormURL)
		if !strings.HasSuffix(query.Get("speeds"), withheldNote) {
			t.Errorf("speeds = %q, want it to end with the explanation", query.Get("speeds"))
		}
	})
	t.Run("a long report with a private word in the device", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: privateDevice(),
			Doctor: longDoctor(600), Private: privateTest})
		if got.FormComplete {
			t.Error("FormComplete = true, want false for a long report")
		}
		if len(got.FormURL) > MaxFormURLBytes {
			t.Errorf("FormURL is %d bytes, want at most %d", len(got.FormURL), MaxFormURLBytes)
		}
		query := formQuery(t, got.FormURL)
		if speeds := query.Get("speeds"); speeds != withheldNote {
			t.Errorf("speeds = %q, want the explanation alone", speeds)
		}
		if _, ok := query["doctor"]; ok {
			t.Error("the short address holds doctor")
		}
	})
	t.Run("a clean report has no mark and no explanation", func(t *testing.T) {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: reportProfile(),
			Doctor: reportDoctor(), Runs: []ReportRun{{Run: reportRun(reportCase(caseConversation, 0, 90, 0.3, 0))}},
			Private: privateTest})
		if strings.Contains(got.FormURL, url.QueryEscape(withheld)) {
			t.Errorf("the address holds the mark: %s", got.FormURL)
		}
	})
}

// TestTheFormStaysWithinItsLimit sweeps the length of a report that holds the
// mark. Every address stays within the limit, and the explanation comes with
// the mark in both the complete form and the short one.
func TestTheFormStaysWithinItsLimit(t *testing.T) {
	complete, short := 0, 0
	for n := 1; n <= 150; n++ {
		got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Profile: privateDevice(),
			Doctor: longDoctor(n), Private: privateTest})
		if len(got.FormURL) > MaxFormURLBytes {
			t.Fatalf("%d findings: FormURL is %d bytes, want at most %d", n, len(got.FormURL), MaxFormURLBytes)
		}
		query := formQuery(t, got.FormURL)
		holds, explained := false, false
		for key := range query {
			holds = holds || strings.Contains(query.Get(key), withheld)
			explained = explained || strings.Contains(query.Get(key), withheldNote)
		}
		if holds && !explained {
			t.Errorf("%d findings: the form holds the mark but not the explanation", n)
		}
		if got.FormComplete {
			complete++
		} else {
			short++
		}
	}
	if complete == 0 || short == 0 {
		t.Errorf("complete forms %d, short forms %d: the sweep did not cross the limit", complete, short)
	}
}
