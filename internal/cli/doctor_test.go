package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/doctor"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

var doctorTime = time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)

// exampleValue is the value that the example fix changes.
type exampleValue struct {
	mu    sync.Mutex
	value string
}

func (v *exampleValue) get() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.value
}

func (v *exampleValue) set(s string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.value = s
}

// exampleChecks are an ok check and a warn check with an in-memory fix.
// They touch no port and no file outside the home.
func exampleChecks(v *exampleValue) []doctor.Check {
	fix := &doctor.Fix{
		ID: "example-fix", Change: "Sets the example value to on.", Proposed: "on",
		Read:    func(context.Context, string) (string, error) { return v.get(), nil },
		Apply:   func(context.Context, string) error { v.set("on"); return nil },
		Restore: func(_ context.Context, _, previous string) error { v.set(previous); return nil },
	}
	return []doctor.Check{
		{ID: "example-ok", Title: "The example passes", Group: doctor.GroupSpork,
			Run: func(context.Context) doctor.Result {
				return doctor.Result{Status: apitypes.DoctorOK, Summary: "All is well.",
					Evidence: []apitypes.DoctorEvidence{{Label: "example", Value: "1"}}}
			}},
		{ID: "example-warn", Title: "The example needs a look", Group: doctor.GroupSpork, Fix: fix,
			Run: func(context.Context) doctor.Result {
				return doctor.Result{Status: apitypes.DoctorWarn, Summary: "The example value is off.",
					Explanation: "Turn it on.", OfferFix: v.get() != "on"}
			}},
	}
}

// exampleDoctorDeps builds a new doctor on the home for each command, as the
// real command does.
func exampleDoctorDeps(t *testing.T, home string, v *exampleValue) *doctorDeps {
	t.Helper()
	return &doctorDeps{newDoctor: func() (doctorService, error) {
		d, err := doctor.NewWith(doctor.Deps{Layout: config.Layout{Home: home}, Now: func() time.Time { return doctorTime }},
			exampleChecks(v)...)
		if err != nil {
			return nil, err
		}
		return d, nil
	}}
}

// runDoctorCmd runs the command line with the doctor command built on deps,
// with stdin as the input.
func runDoctorCmd(t *testing.T, deps *doctorDeps, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := NewRoot(&out, &errOut)
	for _, c := range root.Commands() {
		if c.Name() == "doctor" {
			root.RemoveCommand(c)
		}
	}
	root.AddCommand(newDoctorCmd(deps))
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(args)
	code = exitCodeOf(root.Execute(), &errOut)
	return code, out.String(), errOut.String()
}

// doctorGolden is the output of "spork doctor --json" for the example checks
// with the value off. Scripts read this shape, so it changes only on purpose.
var doctorGolden = `{
  "ran_at": "2031-03-04T05:06:07Z",
  "grade": "B",
  "grade_reason": "1 check needs a look.",
  "deductions": [
    "example-warn"
  ],
  "groups": [
    {
      "id": "spork",
      "title": "Spork",
      "findings": [
        {
          "check": "example-ok",
          "title": "The example passes",
          "status": "ok",
          "summary": "All is well.",
          "explanation": "",
          "evidence": [
            {
              "label": "example",
              "value": "1"
            }
          ],
          "field_note": ""
        },
        {
          "check": "example-warn",
          "title": "The example needs a look",
          "status": "warn",
          "summary": "The example value is off.",
          "explanation": "Turn it on.",
          "evidence": [],
          "field_note": "",
          "fix": {
            "id": "example-fix",
            "change": "Sets the example value to on.",
            "needs_admin": false,
            "applied": false
          }
        }
      ]
    }
  ]
}
`

func TestDoctorJSONSchemaIsStable(t *testing.T) {
	home := t.TempDir()
	deps := exampleDoctorDeps(t, home, &exampleValue{value: "off"})
	code, stdout, stderr := runDoctorCmd(t, deps, "", "doctor", "--json")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	if stdout != doctorGolden {
		t.Errorf("JSON output differs from the golden text.\n--- got:\n%s\n--- want:\n%s", stdout, doctorGolden)
	}
}

func TestDoctorPrintsTheGradeAndTheFindings(t *testing.T) {
	deps := exampleDoctorDeps(t, t.TempDir(), &exampleValue{value: "off"})
	code, stdout, stderr := runDoctorCmd(t, deps, "", "doctor")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	for _, want := range []string{
		"Grade B. 1 check needs a look.",
		"Spork",
		"ok    The example passes: All is well.",
		"warn  The example needs a look: The example value is off.",
		"spork doctor --fix example-fix",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output does not hold %q:\n%s", want, stdout)
		}
	}
}

func TestDoctorCheckRunsOneCheck(t *testing.T) {
	deps := exampleDoctorDeps(t, t.TempDir(), &exampleValue{value: "off"})
	code, stdout, stderr := runDoctorCmd(t, deps, "", "doctor", "--check", "example-ok", "--json")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, `"grade": "A"`) || strings.Count(stdout, `"check":`) != 1 {
		t.Errorf("output = %s, want one finding and grade A", stdout)
	}
}

func TestDoctorUnknownCheckFails(t *testing.T) {
	deps := exampleDoctorDeps(t, t.TempDir(), &exampleValue{value: "off"})
	code, _, stderr := runDoctorCmd(t, deps, "", "doctor", "--check", "nope")
	if code == 0 {
		t.Fatalf("exit code = 0, want a failure")
	}
	if !strings.Contains(stderr, "check_not_found") {
		t.Errorf("stderr = %q, want check_not_found", stderr)
	}
}

func TestDoctorFixAppliesAfterYes(t *testing.T) {
	home := t.TempDir()
	v := &exampleValue{value: "off"}
	deps := exampleDoctorDeps(t, home, v)
	code, stdout, stderr := runDoctorCmd(t, deps, "y\n", "doctor", "--fix", "example-fix")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"Now:    off", "After:  on", "Applied."} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output does not hold %q:\n%s", want, stdout)
		}
	}
	if v.get() != "on" {
		t.Errorf("value = %q, want on", v.get())
	}
	if _, err := os.Stat(filepath.Join(home, "state", "doctor-journal.json")); err != nil {
		t.Errorf("the journal file: %v", err)
	}
}

func TestDoctorFixChangesNothingWithoutYes(t *testing.T) {
	for _, stdin := range []string{"", "n\n"} {
		home := t.TempDir()
		v := &exampleValue{value: "off"}
		deps := exampleDoctorDeps(t, home, v)
		code, stdout, stderr := runDoctorCmd(t, deps, stdin, "doctor", "--fix", "example-fix")
		if code != 0 {
			t.Fatalf("stdin %q: exit code = %d, stderr %q", stdin, code, stderr)
		}
		if !strings.Contains(stdout, "Nothing was changed.") {
			t.Errorf("stdin %q: output does not say nothing changed:\n%s", stdin, stdout)
		}
		if v.get() != "off" {
			t.Errorf("stdin %q: value = %q, want off", stdin, v.get())
		}
		if _, err := os.Stat(filepath.Join(home, "state", "doctor-journal.json")); err == nil {
			t.Errorf("stdin %q: the journal file exists, want none", stdin)
		}
	}
}

func TestDoctorUndoRestoresTheRecordedValue(t *testing.T) {
	home := t.TempDir()
	v := &exampleValue{value: "off"}
	deps := exampleDoctorDeps(t, home, v)
	if code, _, stderr := runDoctorCmd(t, deps, "y\n", "doctor", "--fix", "example-fix"); code != 0 {
		t.Fatalf("apply: exit code = %d, stderr %q", code, stderr)
	}
	code, stdout, stderr := runDoctorCmd(t, deps, "", "doctor", "--undo", "example-fix")
	if code != 0 {
		t.Fatalf("undo: exit code = %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "Undone. The value is off again.") || v.get() != "off" {
		t.Errorf("undo output = %q, value = %q, want the value off again", stdout, v.get())
	}
	code, _, stderr = runDoctorCmd(t, deps, "", "doctor", "--undo", "example-fix")
	if code == 0 || !strings.Contains(stderr, "fix_not_applied") {
		t.Errorf("second undo: exit code %d, stderr %q, want a failure with fix_not_applied", code, stderr)
	}
}

func TestDoctorFlagsExcludeEachOther(t *testing.T) {
	deps := exampleDoctorDeps(t, t.TempDir(), &exampleValue{value: "off"})
	code, _, _ := runDoctorCmd(t, deps, "", "doctor", "--check", "example-ok", "--fix", "example-fix")
	if code == 0 {
		t.Errorf("exit code = 0, want a failure for flags that exclude each other")
	}
}

func TestRunningDaemonPorts(t *testing.T) {
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242, Created: 7,
		ControlAddr: "127.0.0.1:41001", GatewayAddr: "127.0.0.1:41002"}); err != nil {
		t.Fatal(err)
	}
	var asked []proc.Identity
	alive := func(answer bool) func(proc.Identity) bool {
		return func(id proc.Identity) bool {
			asked = append(asked, id)
			return answer
		}
	}

	got := runningDaemonPorts(layout, alive(true))(context.Background())
	if len(got) != 2 || got[0] != 41001 || got[1] != 41002 {
		t.Errorf("ports with a running daemon = %v, want [41001 41002]", got)
	}
	if len(asked) != 1 || asked[0].PID != 4242 || asked[0].Created != 7 {
		t.Errorf("alive asked about %+v, want PID 4242 and created 7", asked)
	}
	if got := runningDaemonPorts(layout, alive(false))(context.Background()); got != nil {
		t.Errorf("ports with a dead daemon = %v, want nil", got)
	}
	empty := config.Layout{Home: t.TempDir()}
	if got := runningDaemonPorts(empty, alive(true))(context.Background()); got != nil {
		t.Errorf("ports on a home without a run file = %v, want nil", got)
	}
}

// TestDaemonMemory checks that the memory of the doctor is the memory of the
// daemon's process when the run file names a live one, and the memory of this
// command otherwise. No process starts.
func TestDaemonMemory(t *testing.T) {
	layout := config.Layout{Home: configtest.Home(t)}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := client.WriteRunInfo(layout, client.RunInfo{PID: 4242, Created: 7,
		ControlAddr: "127.0.0.1:41001", GatewayAddr: "127.0.0.1:41002"}); err != nil {
		t.Fatal(err)
	}
	ofProcess := func(pid int) (winsys.MemoryStatus, error) {
		return winsys.MemoryStatus{PhysicalTotalBytes: uint64(pid)}, nil
	}
	ofThis := func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{PhysicalTotalBytes: 1}, nil }
	alive := func(answer bool) func(proc.Identity) bool {
		return func(id proc.Identity) bool {
			return answer && id.PID == 4242 && id.Created == 7
		}
	}

	got, err := daemonMemory(layout, alive(true), ofProcess, ofThis)
	if err != nil || got.PhysicalTotalBytes != 4242 {
		t.Errorf("memory with a running daemon = %d, %v; want the memory of PID 4242", got.PhysicalTotalBytes, err)
	}
	got, _ = daemonMemory(layout, alive(false), ofProcess, ofThis)
	if got.PhysicalTotalBytes != 1 {
		t.Errorf("memory with a dead daemon = %d, want the memory of this command", got.PhysicalTotalBytes)
	}
	empty := config.Layout{Home: t.TempDir()}
	got, _ = daemonMemory(empty, alive(true), ofProcess, ofThis)
	if got.PhysicalTotalBytes != 1 {
		t.Errorf("memory on a home without a run file = %d, want the memory of this command", got.PhysicalTotalBytes)
	}
}

func TestDoctorHelpNamesTheHomeFix(t *testing.T) {
	_, out, _ := run(t, "doctor", "--help")
	if !strings.Contains(out, "home-private") {
		t.Errorf("the help of doctor does not name the home fix:\n%s", out)
	}
	if strings.Contains(out, "Doctor offers no fix today") {
		t.Errorf("the help of doctor still says that no fix is offered:\n%s", out)
	}
}

// TestDoctorFixWorksOnAnOpenHome runs the real command on an open temporary
// home: "n" changes nothing and writes no journal, "y" makes the home private,
// and --undo puts the mode back.
func TestDoctorFixWorksOnAnOpenHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode of a folder is read on Linux; the Windows fix test runs with the hardware tests")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "state", "recipes", "engines", "tools", "logs", "cache", "history"} {
		if err := os.Mkdir(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o777); err != nil {
		t.Fatal(err)
	}
	mode := func() os.FileMode {
		info, err := os.Stat(home)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	deps := &doctorDeps{newDoctor: func() (doctorService, error) {
		return doctor.New(doctor.Deps{Layout: config.Layout{Home: home}})
	}}

	if code, _, stderr := runDoctorCmd(t, deps, "n\n", "doctor", "--fix", "home-private"); code != 0 {
		t.Fatalf("fix with no: exit code %d, stderr %q", code, stderr)
	}
	if mode() != 0o777 {
		t.Errorf("mode after no = %v, want 0777", mode())
	}
	if _, err := os.Stat(filepath.Join(home, "state", "doctor-journal.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the journal exists after no: %v", err)
	}

	if code, out, stderr := runDoctorCmd(t, deps, "y\n", "doctor", "--fix", "home-private"); code != 0 {
		t.Fatalf("fix with yes: exit code %d, stderr %q, output %q", code, stderr, out)
	}
	if mode() != 0o700 {
		t.Errorf("mode after yes = %v, want 0700", mode())
	}

	if code, _, stderr := runDoctorCmd(t, deps, "", "doctor", "--undo", "home-private"); code != 0 {
		t.Fatalf("undo: exit code %d, stderr %q", code, stderr)
	}
	if mode() != 0o777 {
		t.Errorf("mode after undo = %v, want 0777", mode())
	}
}

// TestDoctorAdaptersPutBasaltFirst checks the order of the engines of the
// command line, which is the order of the daemon. The primary engine is the
// first one, and the engine checks depend on it.
func TestDoctorAdaptersPutBasaltFirst(t *testing.T) {
	var ids []engine.ID
	for _, a := range doctorAdapters() {
		ids = append(ids, a.ID())
	}
	want := []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM}
	if len(ids) != len(want) {
		t.Fatalf("adapters = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("adapter %d = %s, want %s", i, ids[i], want[i])
		}
	}
}
