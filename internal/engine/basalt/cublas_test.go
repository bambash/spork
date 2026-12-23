package basalt

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

// skipOnWindows skips a test whose folder needs a path without a colon. A
// Windows temporary folder has one, and Windows never uses the setting.
func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the loader folder of Linux needs a path without a colon, and a Windows temporary folder has one")
	}
}

// writeLibraries writes the two cuBLAS files of Basalt into dir. The bytes are
// invented.
func writeLibraries(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range LoaderLibraries() {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("invented library"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// loaderValues returns the values of every variable of env named name, in
// any letter case.
func loaderValues(env []string, name string) []string {
	var out []string
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, name) {
			out = append(out, value)
		}
	}
	return out
}

// planWith returns the plan of a valid request of the adapter, with the
// installation root and the base environment that the test names.
func planWith(t *testing.T, a *Adapter, root string, base []string, env map[string]string) (engine.LaunchPlan, error) {
	t.Helper()
	req := validRequest(t)
	req.Installation = installationOf(root)
	if base != nil {
		req.BaseEnv = append(req.BaseEnv, base...)
	}
	req.Env = env
	return a.Plan(context.Background(), req)
}

// allowAll is an Access function that reports no change by another account.
func allowAll(string) config.FolderAccess { return config.FolderAccess{} }

// refuseAll is an Access function that reports another account that can
// change the folder.
func refuseAll(string) config.FolderAccess {
	return config.FolderAccess{Open: config.Openness{Change: true}}
}

func TestPlanSetsTheFolderOfTheCopy(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	folder := filepath.Join(root, CublasFolder)
	writeLibraries(t, folder)

	plan, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := loaderValues(plan.Env, "LD_LIBRARY_PATH")
	if len(got) != 1 || got[0] != folder {
		t.Errorf("LD_LIBRARY_PATH = %q, want exactly %q", got, folder)
	}
	if strings.Contains(got[0], ":") {
		t.Errorf("LD_LIBRARY_PATH %q holds a colon", got[0])
	}
}

func TestALoaderVariableOfThePersonNeverReachesBasalt(t *testing.T) {
	// The first case runs on every system: it needs no folder with a
	// loader path. The other two need a path without a colon.
	person := []string{"LD_LIBRARY_PATH=/evil", "LD_PRELOAD=/evil.so", "LD_AUDIT=/evil.so"}
	copyRoot := t.TempDir()
	writeLibraries(t, filepath.Join(copyRoot, CublasFolder))
	setting := t.TempDir()
	writeLibraries(t, setting)

	for _, tc := range []struct {
		name string
		a    *Adapter
		root string
		want []string
		skip bool
	}{
		{"no folder", New(Options{GOOS: "linux"}), t.TempDir(), nil, false},
		{"the folder of the copy", New(Options{GOOS: "linux"}), copyRoot, []string{filepath.Join(copyRoot, CublasFolder)}, true},
		{"the folder of the setting", New(Options{GOOS: "linux", CublasDir: setting, Access: allowAll}), copyRoot, []string{setting}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip {
				skipOnWindows(t)
			}
			plan, err := planWith(t, tc.a, tc.root, person, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range plan.Env {
				if strings.Contains(entry, "evil") {
					t.Errorf("the plan gives the engine %q", entry)
				}
			}
			for _, name := range []string{"LD_PRELOAD", "LD_AUDIT"} {
				if len(loaderValues(plan.Env, name)) != 0 {
					t.Errorf("the engine gets %s", name)
				}
			}
			if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, tc.want) {
				t.Errorf("LD_LIBRARY_PATH = %q, want %q", got, tc.want)
			}
			env, err := tc.a.DoctorEnv(tc.root, person)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range env {
				if strings.Contains(entry, "evil") {
					t.Errorf("the doctor gets %q", entry)
				}
			}
		})
	}
}

// equalStrings reports whether two lists hold the same texts in the same order.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestARecipeCannotSetTheLoaderPath(t *testing.T) {
	for _, a := range []*Adapter{New(Options{GOOS: "linux"}), New(Options{GOOS: "windows"})} {
		_, err := planWith(t, a, t.TempDir(), nil, map[string]string{"LD_LIBRARY_PATH": "/evil"})
		if !engine.HasCode(err, engine.CodeEnvRefused) {
			t.Errorf("on %s: the recipe sets LD_LIBRARY_PATH: err = %v, want %s", a.goos, err, engine.CodeEnvRefused)
		}
	}
	// The adapter sets the variable here, and the recipe still may not.
	skipOnWindows(t)
	root := t.TempDir()
	writeLibraries(t, filepath.Join(root, CublasFolder))
	if _, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, map[string]string{"LD_LIBRARY_PATH": "/evil"}); !engine.HasCode(err, engine.CodeEnvRefused) {
		t.Errorf("with the folder of the copy: err = %v, want %s", err, engine.CodeEnvRefused)
	}
}

func TestOneMissingLibraryLeavesTheSystemSearch(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	folder := filepath.Join(root, CublasFolder)
	writeLibraries(t, folder)
	if err := os.Remove(filepath.Join(folder, "libcublasLt.so.13")); err != nil {
		t.Fatal(err)
	}
	plan, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); len(got) != 0 {
		t.Errorf("LD_LIBRARY_PATH = %q, want none", got)
	}
}

func TestTheSettingWinsOverTheCopy(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	writeLibraries(t, filepath.Join(root, CublasFolder))
	setting := t.TempDir()
	writeLibraries(t, setting)

	a := New(Options{GOOS: "linux", CublasDir: setting, Access: allowAll})
	plan, err := planWith(t, a, root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{setting}) {
		t.Errorf("LD_LIBRARY_PATH = %q, want the setting %q", got, setting)
	}
}

func TestTheSettingIsRefused(t *testing.T) {
	skipOnWindows(t)
	outside := t.TempDir()
	writeLibraries(t, outside)

	tests := []struct {
		name   string
		setup  func(t *testing.T) string
		access func(string) config.FolderAccess
	}{
		{"a library is missing", func(t *testing.T) string {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "libcublas.so.13"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return dir
		}, allowAll},
		{"the folder does not exist", func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "missing")
		}, allowAll},
		{"a library is a link out of the folder", func(t *testing.T) string {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "libcublas.so.13"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "libcublasLt.so.13"), filepath.Join(dir, "libcublasLt.so.13")); err != nil {
				t.Skipf("the system cannot make a link: %v", err)
			}
			return dir
		}, allowAll},
		{"another account can change the folder", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			return dir
		}, refuseAll},
		{"Spork cannot read who can change the folder", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			return dir
		}, func(string) config.FolderAccess { return config.FolderAccess{Err: errors.New("no list")} }},
		{"a relative folder", func(t *testing.T) string { return "rel-folder-xyz" }, allowAll},
		{"a folder with two dots", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			return dir + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(dir)
		}, allowAll},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.setup(t)
			a := New(Options{GOOS: "linux", CublasDir: dir, Access: tc.access})
			err := a.CheckCublasDir()
			if !engine.HasCode(err, CodeCublasDir) {
				t.Fatalf("CheckCublasDir = %v, want %s", err, CodeCublasDir)
			}
			if strings.Contains(err.Error(), dir) {
				t.Errorf("the message holds the folder: %v", err)
			}
			if _, err := planWith(t, a, t.TempDir(), nil, nil); !engine.HasCode(err, CodeCublasDir) {
				t.Errorf("Plan with the setting = %v, want %s", err, CodeCublasDir)
			}
		})
	}
}

func TestAFolderAnotherAccountCanChangeIsRefusedOnDisk(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeLibraries(t, dir)
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := New(Options{GOOS: "linux", CublasDir: dir}).CheckCublasDir(); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("a folder with the mode 0777: CheckCublasDir = %v, want %s", err, CodeCublasDir)
	}
}

func TestALibraryAnotherAccountCanChangeIsRefusedOnDisk(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeLibraries(t, dir)
	if err := os.Chmod(filepath.Join(dir, "libcublas.so.13"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := New(Options{GOOS: "linux", CublasDir: dir, Access: allowAll}).CheckCublasDir(); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("a library with the mode 0666: CheckCublasDir = %v, want %s", err, CodeCublasDir)
	}
}

// TestSafeOwnership is the policy of the owner check. It is a pure function,
// so the table runs on every system, for a folder and for a library file.
func TestSafeOwnership(t *testing.T) {
	const me = 1000
	for _, tc := range []struct {
		kind  string
		uid   int
		known bool
		mode  fs.FileMode
		want  bool
	}{
		{"folder", me, true, fs.ModeDir | 0o755, true},
		{"folder", 0, true, fs.ModeDir | 0o755, true},
		{"folder", me, true, fs.ModeDir | 0o700, true},
		{"folder", 1001, true, fs.ModeDir | 0o755, false},
		{"folder", me, true, fs.ModeDir | 0o775, false},
		{"folder", me, true, fs.ModeDir | 0o757, false},
		{"folder", me, false, fs.ModeDir | 0o755, false},
		{"file", me, true, 0o644, true},
		{"file", 0, true, 0o644, true},
		{"file", me, true, 0o600, true},
		{"file", me, true, 0o666, false},
		{"file", me, true, 0o664, false},
		{"file", 1001, true, 0o644, false},
		{"file", me, false, 0o644, false},
	} {
		if got := safeOwnership(tc.uid, tc.known, tc.mode, me); got != tc.want {
			t.Errorf("%s owned by %d (known %v) with mode %v: safe = %v, want %v", tc.kind, tc.uid, tc.known, tc.mode, got, tc.want)
		}
	}
}

// TestAFolderOrFileThatAnotherAccountCanChangeIsRefusedOnDisk makes the
// folder group-writable on a real file system, and sees the refusal.
func TestAFolderThatTheGroupCanChangeIsRefusedOnDisk(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeLibraries(t, dir)
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := New(Options{GOOS: "linux", CublasDir: dir, Access: allowAll}).CheckCublasDir(); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("a folder with the mode 0775: CheckCublasDir = %v, want %s", err, CodeCublasDir)
	}
}

func TestAStartRefusesAFolderThatChanged(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeLibraries(t, dir)
	a := New(Options{GOOS: "linux", CublasDir: dir})
	if _, err := planWith(t, a, t.TempDir(), nil, nil); err != nil {
		t.Fatalf("the first start: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := planWith(t, a, t.TempDir(), nil, nil); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("a start after the folder became open: err = %v, want %s", err, CodeCublasDir)
	}
}

func TestWindowsGetsNoLoaderPath(t *testing.T) {
	setting := t.TempDir()
	writeLibraries(t, setting)
	root := t.TempDir()
	writeLibraries(t, filepath.Join(root, CublasFolder))

	a := New(Options{GOOS: "windows", CublasDir: setting, Access: refuseAll})
	if err := a.CheckCublasDir(); err != nil {
		t.Errorf("CheckCublasDir on Windows = %v, want nil: the setting has no effect there", err)
	}
	plan, err := planWith(t, a, root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); len(got) != 0 {
		t.Errorf("Windows gets LD_LIBRARY_PATH = %q", got)
	}
}

func TestDoctorEnvEqualsThePlan(t *testing.T) {
	skipOnWindows(t)
	setting := t.TempDir()
	writeLibraries(t, setting)
	a := New(Options{GOOS: "linux", CublasDir: setting, Access: allowAll})
	root := t.TempDir()

	plan, err := planWith(t, a, root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	doctor, err := a.DoctorEnv(root, []string{"PATH=/bin", "LD_LIBRARY_PATH=/evil"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := loaderValues(doctor, "LD_LIBRARY_PATH"), loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, want) {
		t.Errorf("the doctor has LD_LIBRARY_PATH %q, the plan %q", got, want)
	}
}

func TestTheProbeGetsNoLoaderPath(t *testing.T) {
	skipOnWindows(t)
	setting := t.TempDir()
	writeLibraries(t, setting)
	a := New(Options{GOOS: "linux", CublasDir: setting, Access: allowAll, Environ: func() []string { return []string{"PATH=/bin"} }})
	env, err := a.scrubbedEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(env, "LD_LIBRARY_PATH"); len(got) != 0 {
		t.Errorf("the probe gets LD_LIBRARY_PATH = %q", got)
	}
}

func TestCheckSettingsGetsTheLoaderPathOfTheStart(t *testing.T) {
	skipOnWindows(t)
	root := t.TempDir()
	writeLibraries(t, filepath.Join(root, CublasFolder))
	rec := &recordRunner{}
	req := validRequest(t)
	req.Installation = installationOf(root)
	req.BaseEnv = append(req.BaseEnv, "LD_PRELOAD=/evil.so")
	if _, err := New(Options{GOOS: "linux", Runner: rec}).CheckSettings(context.Background(), req.Installation, req); err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(rec.env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{filepath.Join(root, CublasFolder)}) {
		t.Errorf("the check gets LD_LIBRARY_PATH = %q", got)
	}
	if len(loaderValues(rec.env, "LD_PRELOAD")) != 0 {
		t.Error("the check gets LD_PRELOAD")
	}
}

// recordRunner keeps the environment of the last command, and answers an
// accepted settings check.
type recordRunner struct {
	env []string
}

func (r *recordRunner) Run(_ context.Context, c Command) (Result, error) {
	r.env = c.Env
	return Result{Stdout: []byte(`{"ok": true}`)}, nil
}

func TestPlainLoaderFolder(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/opt/cublas", true},
		{"/opt/a:b", false},
		{"/opt/a;b", false},
		{"/opt/$LIB", false},
	} {
		if got := plainLoaderFolder(tc.path); got != tc.want {
			t.Errorf("plainLoaderFolder(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
