package basalt

import (
	"context"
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

// writeLibraries writes the two cuBLAS files of Basalt into dir, with the
// modes that the owner rule accepts. t.TempDir is 0775 under a umask of 002,
// so the mode of the folder is set.
func writeLibraries(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range LoaderLibraries() {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("invented library"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(dir, name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeCudaLayout writes a folder in the layout of a CUDA library folder, with
// invented names: version links, a library that the links name, and a stubs
// subfolder.
func writeCudaLayout(t *testing.T, dir string) {
	t.Helper()
	writeLibraries(t, dir)
	for _, name := range []string{"libcublas.so.13.1.2", "libcublasLt.so.13.1.2", "libcudart.so.13", "libnvrtc.so.13"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("invented library"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{{"libcublas.so.13", "libcublas.so.13.1.2"}, {"libcublasLt.so.13", "libcublasLt.so.13.1.2"}} {
		if err := os.Remove(filepath.Join(dir, pair[0])); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(pair[1], filepath.Join(dir, pair[0])); err != nil {
			t.Skipf("the system cannot make a link: %v", err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "stubs"), 0o755); err != nil {
		t.Fatal(err)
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

// resolved returns path with its links followed, for the expected value.
func resolved(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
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
	if len(got) != 1 || got[0] != resolved(t, folder) {
		t.Errorf("LD_LIBRARY_PATH = %q, want exactly %q", got, resolved(t, folder))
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
		{"the folder of the copy", New(Options{GOOS: "linux"}), copyRoot, []string{resolved(t, filepath.Join(copyRoot, CublasFolder))}, true},
		{"the folder of the setting", New(Options{GOOS: "linux", CublasDir: setting, Access: allowAll}), copyRoot, []string{resolved(t, setting)}, true},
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
	if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{resolved(t, setting)}) {
		t.Errorf("LD_LIBRARY_PATH = %q, want the setting %q", got, resolved(t, setting))
	}
}

// TestTheSettingIsRefused runs the rules that need a real disk: a missing
// library, a link out of the folder, a folder that another account can change,
// a path with colons and dollar signs, and a relative path that exists.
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
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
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
			writeLibraries(t, dir)
			if err := os.Remove(filepath.Join(dir, "libcublasLt.so.13")); err != nil {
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
		}, func(string) config.FolderAccess { return config.FolderAccess{Err: os.ErrPermission} }},
		{"a folder with a colon in its name", func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "a:b")
			writeLibraries(t, dir)
			return dir
		}, allowAll},
		{"a folder with a dollar sign in its name", func(t *testing.T) string {
			dir := filepath.Join(t.TempDir(), "$LIB")
			writeLibraries(t, dir)
			return dir
		}, allowAll},
		{"a folder with two dots", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			return dir + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(dir)
		}, allowAll},
		{"a library that the group can change", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			if err := os.Chmod(filepath.Join(dir, "libcublas.so.13"), 0o664); err != nil {
				t.Fatal(err)
			}
			return dir
		}, allowAll},
		{"a folder with glibc-hwcaps", func(t *testing.T) string {
			dir := t.TempDir()
			writeLibraries(t, dir)
			if err := os.Mkdir(filepath.Join(dir, "glibc-hwcaps"), 0o755); err != nil {
				t.Fatal(err)
			}
			return dir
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

// TestARelativeSettingIsRefusedByThePathRule uses a relative path to a folder
// that holds both libraries, so that only the rule of a full path refuses it.
func TestARelativeSettingIsRefusedByThePathRule(t *testing.T) {
	skipOnWindows(t)
	parent := t.TempDir()
	t.Chdir(parent)
	writeLibraries(t, filepath.Join(parent, "relative-cublas"))

	a := New(Options{GOOS: "linux", CublasDir: "relative-cublas", Access: allowAll})
	err := a.CheckCublasDir()
	if !engine.HasCode(err, CodeCublasDir) || !strings.Contains(err.Error(), "not a full path") {
		t.Errorf("CheckCublasDir = %v, want %s for a relative path", err, CodeCublasDir)
	}
}

// TestTheSettingIsAResolvedLink checks that the variable gets the resolved
// path: a setting that is a link to a good folder gives the target, and a link
// to a bad folder is refused.
func TestTheSettingIsAResolvedLink(t *testing.T) {
	skipOnWindows(t)
	target := t.TempDir()
	writeLibraries(t, target)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("the system cannot make a link: %v", err)
	}
	a := New(Options{GOOS: "linux", CublasDir: link, Access: allowAll})
	plan, err := planWith(t, a, t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{resolved(t, target)}) {
		t.Errorf("LD_LIBRARY_PATH = %q, want the target %q", got, resolved(t, target))
	}

	bad := t.TempDir()
	writeLibraries(t, bad)
	if err := os.Chmod(bad, 0o777); err != nil {
		t.Fatal(err)
	}
	badLink := filepath.Join(t.TempDir(), "badlink")
	if err := os.Symlink(bad, badLink); err != nil {
		t.Skipf("the system cannot make a link: %v", err)
	}
	if err := New(Options{GOOS: "linux", CublasDir: badLink, Access: allowAll}).CheckCublasDir(); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("a link to a folder that another account can change: CheckCublasDir = %v, want %s", err, CodeCublasDir)
	}
}

// TestTheCopyFolderIsCheckedToo: the folder of the copy goes through the same
// check, and a folder that fails it refuses the start.
func TestTheCopyFolderIsCheckedToo(t *testing.T) {
	skipOnWindows(t)
	t.Run("a folder that another account can change", func(t *testing.T) {
		root := t.TempDir()
		folder := filepath.Join(root, CublasFolder)
		writeLibraries(t, folder)
		if err := os.Chmod(folder, 0o777); err != nil {
			t.Fatal(err)
		}
		if _, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil); !engine.HasCode(err, CodeCublasDir) || !strings.Contains(err.Error(), CublasFolder) {
			t.Errorf("Plan = %v, want %s that names %s", err, CodeCublasDir, CublasFolder)
		}
	})
	t.Run("a library that is a link out of the folder", func(t *testing.T) {
		root := t.TempDir()
		folder := filepath.Join(root, CublasFolder)
		writeLibraries(t, folder)
		outside := t.TempDir()
		writeLibraries(t, outside)
		if err := os.Remove(filepath.Join(folder, "libcublas.so.13")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "libcublas.so.13"), filepath.Join(folder, "libcublas.so.13")); err != nil {
			t.Skipf("the system cannot make a link: %v", err)
		}
		if _, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil); !engine.HasCode(err, CodeCublasDir) {
			t.Errorf("Plan = %v, want %s", err, CodeCublasDir)
		}
	})
	t.Run("an entry that another account owns", func(t *testing.T) {
		root := t.TempDir()
		folder := filepath.Join(root, CublasFolder)
		writeLibraries(t, folder)
		if err := os.WriteFile(filepath.Join(folder, "libstdc++.so.6"), []byte("x"), 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(folder, "libstdc++.so.6"), 0o666); err != nil {
			t.Fatal(err)
		}
		if _, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil); !engine.HasCode(err, CodeCublasDir) {
			t.Errorf("Plan = %v, want %s for a library with the mode 0666", err, CodeCublasDir)
		}
	})
	t.Run("a CUDA layout passes", func(t *testing.T) {
		root := t.TempDir()
		folder := filepath.Join(root, CublasFolder)
		writeCudaLayout(t, folder)
		plan, err := planWith(t, New(Options{GOOS: "linux"}), root, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := loaderValues(plan.Env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{resolved(t, folder)}) {
			t.Errorf("LD_LIBRARY_PATH = %q, want %q", got, resolved(t, folder))
		}
	})
}

// TestTheSettingPassesAndRefusesDoctorAndCheck: the doctor of the copy and the
// check of the settings both get the same folder, and refuse a bad one.
func TestTheSettingPassesAndRefusesDoctorAndCheck(t *testing.T) {
	skipOnWindows(t)
	good := t.TempDir()
	writeLibraries(t, good)
	root := t.TempDir()

	a := New(Options{GOOS: "linux", CublasDir: good, Access: allowAll})
	env, err := a.DoctorEnv(root, []string{"PATH=/bin"})
	if err != nil {
		t.Fatal(err)
	}
	if got := loaderValues(env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{resolved(t, good)}) {
		t.Errorf("the doctor has LD_LIBRARY_PATH %q, want %q", got, resolved(t, good))
	}

	bad := t.TempDir()
	writeLibraries(t, bad)
	if err := os.Chmod(bad, 0o777); err != nil {
		t.Fatal(err)
	}
	badAdapter := New(Options{GOOS: "linux", CublasDir: bad, Access: allowAll})
	if _, err := badAdapter.DoctorEnv(root, []string{"PATH=/bin"}); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("the doctor with a bad folder: err = %v, want %s", err, CodeCublasDir)
	}

	rec := &recordRunner{}
	req := validRequest(t)
	req.Installation = installationOf(root)
	if _, err := New(Options{GOOS: "linux", CublasDir: bad, Access: allowAll, Runner: rec}).CheckSettings(context.Background(), req.Installation, req); !engine.HasCode(err, CodeCublasDir) {
		t.Errorf("the check of the settings with a bad folder: err = %v, want %s", err, CodeCublasDir)
	}
	if rec.env != nil {
		t.Error("the check ran a program although the folder is bad")
	}
}

func TestAFolderAnotherAccountCanChangeIsRefusedOnDisk(t *testing.T) {
	skipOnWindows(t)
	dir := t.TempDir()
	writeLibraries(t, dir)
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := New(Options{GOOS: "linux", CublasDir: dir, Access: allowAll}).CheckCublasDir(); !engine.HasCode(err, CodeCublasDir) {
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
	if got := loaderValues(rec.env, "LD_LIBRARY_PATH"); !equalStrings(got, []string{resolved(t, filepath.Join(root, CublasFolder))}) {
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
