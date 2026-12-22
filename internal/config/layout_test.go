package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLayoutPaths(t *testing.T) {
	home := t.TempDir()
	l := Layout{Home: home}
	tests := []struct {
		name string
		got  string
		want []string
	}{
		{"ConfigFile", l.ConfigFile(), []string{"config.toml"}},
		{"RunDir", l.RunDir(), []string{"run"}},
		{"InstancesDir", l.InstancesDir(), []string{"run", "instances"}},
		{"DaemonFile", l.DaemonFile(), []string{"run", "daemon.json"}},
		{"DaemonLock", l.DaemonLock(), []string{"run", "daemon.lock"}},
		{"AdminTokenFile", l.AdminTokenFile(), []string{"run", "admin.token"}},
		{"SessionsFile", l.SessionsFile(), []string{"run", "sessions.json"}},
		{"WorkbenchPasswordFile", l.WorkbenchPasswordFile(), []string{"run", "password.json"}},
		{"StateDir", l.StateDir(), []string{"state"}},
		{"RecipesDir", l.RecipesDir(), []string{"recipes"}},
		{"EnginesDir", l.EnginesDir(), []string{"engines"}},
		{"ToolsDir", l.ToolsDir(), []string{"tools"}},
		{"LogsDir", l.LogsDir(), []string{"logs"}},
		{"CacheDir", l.CacheDir(), []string{"cache"}},
		{"HistoryDir", l.HistoryDir(), []string{"history"}},
		{"ChatsDir", l.ChatsDir(), []string{"history", "chats"}},
	}
	seen := map[string]string{}
	for _, tt := range tests {
		want := filepath.Join(append([]string{home}, tt.want...)...)
		if tt.got != want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, want)
		}
		if other, ok := seen[tt.got]; ok {
			t.Errorf("%s and %s are the same path, %q", tt.name, other, tt.got)
		}
		seen[tt.got] = tt.name
	}
}

func TestTheCertificateFilesAreInTheRunFolder(t *testing.T) {
	l := Layout{Home: t.TempDir()}
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"CAFile", l.CAFile(), "ca.pem"},
		{"CAKeyFile", l.CAKeyFile(), "ca.key"},
		{"WorkbenchCertFile", l.WorkbenchCertFile(), "workbench.pem"},
		{"WorkbenchKeyFile", l.WorkbenchKeyFile(), "workbench.key"},
	}
	for _, tt := range tests {
		want := filepath.Join(l.RunDir(), tt.want)
		if tt.got != want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, want)
		}
	}
}

func TestEnsureCreatesTheFolders(t *testing.T) {
	// The folders that Ensure makes, relative to the home.
	folders := []string{".", "run", "state", "recipes", "engines", "tools", "logs", "cache", "history"}
	// The home is two levels down, so Ensure has to make its parents too.
	home := filepath.Join(t.TempDir(), "data", "spork")
	l := Layout{Home: home}
	if err := l.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, name := range folders {
		info, err := os.Stat(filepath.Join(home, name))
		if err != nil {
			t.Errorf("folder %s: %v", name, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("%s is not a folder", name)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Errorf("mode of %s = %o, want 700", name, info.Mode().Perm())
		}
	}

	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(folders)-1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("the home holds %q, want only the %d folders", names, len(folders)-1)
	}
}

func TestEnsureLeavesWhatExists(t *testing.T) {
	home := filepath.Join(t.TempDir(), "spork")
	l := Layout{Home: home}
	// The home is private, so Ensure accepts it whatever the umask is. Only
	// the state folder gets the wider mode.
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.StateDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	// MkdirAll applies the umask; set the mode outright.
	if err := os.Chmod(l.StateDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(l.StateDir(), "fleet.json")
	if err := os.WriteFile(kept, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := l.Ensure(); err != nil {
			t.Fatalf("Ensure: %v", err)
		}
	}
	if data, err := os.ReadFile(kept); err != nil || string(data) != "{}" {
		t.Errorf("the file in the state folder = %q, %v; want it as it was", data, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(l.StateDir())
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Errorf("mode of the folder that existed = %o, want it unchanged at 755", info.Mode().Perm())
		}
	}
}

func TestEnsureRefusesAHomeThatIsNotAFullPath(t *testing.T) {
	// Run in an empty folder, so a folder made by mistake is seen and is
	// removed with the test.
	t.Chdir(t.TempDir())
	for _, home := range []string{"", "spork-home", "./spork-home"} {
		err := Layout{Home: home}.Ensure()
		var p Problem
		if !errors.As(err, &p) || p.Code != CodeHomeNotResolved {
			t.Errorf("Ensure with the home %q: error = %#v, want a Problem with the code %s", home, err, CodeHomeNotResolved)
			continue
		}
		if !strings.Contains(p.Message, "full path") || !strings.Contains(p.Message, quote(home)) {
			t.Errorf("message %q does not name the home and say what is wrong with it", p.Message)
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Ensure made %d entries in the working directory", len(entries))
	}
}

func TestEnsureReportsAFileInTheWay(t *testing.T) {
	const next = ". Rename or move the file, or set SPORK_HOME to another folder."
	home := func(l Layout) string { return l.Home }
	tests := []struct {
		name string
		// file returns the path of the file to put in the way.
		file func(l Layout) string
		// folder returns the folder that Ensure fails to create.
		folder func(l Layout) string
	}{
		{"where a folder of the home belongs", Layout.RunDir, Layout.RunDir},
		{"where a later folder belongs", Layout.LogsDir, Layout.LogsDir},
		{"where the home belongs", home, home},
		// The message names the part of the path that is a file, which is
		// not the folder that Ensure tried to create.
		{"where the folder of the home belongs", func(l Layout) string { return filepath.Dir(l.Home) }, home},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := Layout{Home: filepath.Join(t.TempDir(), "base", "home")}
			file := tt.file(l)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("not a folder"), 0o600); err != nil {
				t.Fatal(err)
			}

			err := l.Ensure()
			var p Problem
			if !errors.As(err, &p) || p.Code != CodeHomeUnwritable {
				t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeHomeUnwritable)
			}
			what := "a file has that name"
			if file != tt.folder(l) {
				what = file + " is a file, not a folder"
			}
			want := "Spork cannot create the folder " + tt.folder(l) + ": " + what + next
			if p.Message != want || err.Error() != want {
				t.Errorf("message = %q\n   want %q", p.Message, want)
			}
			if p.Key != "" {
				t.Errorf("Key = %q, want none: the problem is not about one setting", p.Key)
			}
			// The error of the system stays in the chain for a caller that
			// asks.
			var pathErr *fs.PathError
			if !errors.As(err, &pathErr) {
				t.Errorf("the chain of %#v does not hold the error of the system", err)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "not a folder" {
				t.Errorf("the file in the way = %q, %v; want it as it was", data, err)
			}
		})
	}
}

// The hint about the rights of the account shows for a refusal of the system
// and for nothing else. No test can make the system refuse on every system
// and for every user, so the errors here are made by hand.
func TestUncreatable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home", "run")
	start := "Spork cannot create the folder " + dir + ": "
	tests := []struct {
		name  string
		cause error
		want  string
	}{
		{
			"the system refuses",
			&fs.PathError{Op: "mkdir", Path: dir, Err: fs.ErrPermission},
			"permission denied. Check that your account can create a folder there, or set SPORK_HOME to another folder.",
		},
		{
			"another failure",
			&fs.PathError{Op: "mkdir", Path: dir, Err: errors.New("no space left on device")},
			"no space left on device.",
		},
		{
			"an error without a path",
			errors.New("the disk is gone"),
			"the disk is gone.",
		},
	}
	for _, tt := range tests {
		err := uncreatable(dir, tt.cause)
		var p Problem
		if !errors.As(err, &p) || p.Code != CodeHomeUnwritable {
			t.Errorf("%s: error = %#v, want a Problem with the code %s", tt.name, err, CodeHomeUnwritable)
			continue
		}
		if p.Message != start+tt.want {
			t.Errorf("%s: message = %q\n   want %q", tt.name, p.Message, start+tt.want)
		}
		if !errors.Is(err, tt.cause) {
			t.Errorf("%s: the error does not keep its cause", tt.name)
		}
	}
}

// TestEnsureRefusesAnOpenHomeOnLinux changes the mode of a home that the test
// made. Ensure refuses a group or other write bit, accepts a read bit, and
// leaves the mode as it was.
func TestEnsureRefusesAnOpenHomeOnLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode bits of a folder are read on Linux; the fakes and the hardware tests cover Windows")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	l := Layout{Home: home}
	for _, mode := range []os.FileMode{0o777, 0o770, 0o720, 0o702} {
		if err := os.Chmod(home, mode); err != nil {
			t.Fatal(err)
		}
		err := l.Ensure()
		var p Problem
		if !errors.As(err, &p) || p.Code != CodeHomeOpen {
			t.Errorf("mode %o: error = %#v, want a Problem with the code %s", mode, err, CodeHomeOpen)
		}
		if !errors.As(err, &p) || !strings.Contains(p.Message, "spork doctor --fix home-private") {
			t.Errorf("mode %o: the message does not name the fix of the home folder: %#v", mode, err)
		}
		if _, err := os.Stat(l.RunDir()); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("mode %o: the run folder was made in a home that Ensure refused", mode)
		}
		info, err := os.Stat(home)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("Ensure changed the mode to %o, want %o", info.Mode().Perm(), mode)
		}
	}
	if err := os.Chmod(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := l.Ensure(); err != nil {
		t.Fatalf("Ensure of a home that others can only read: %v", err)
	}
	if err := os.Chmod(l.EnginesDir(), 0o770); err != nil {
		t.Fatal(err)
	}
	err := l.Ensure()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeOpen || !strings.Contains(p.Message, l.EnginesDir()) {
		t.Errorf("error = %#v, want a Problem with the code %s that names the engines folder", err, CodeHomeOpen)
	}
	if strings.Contains(p.Message, "--fix") {
		t.Errorf("the message of an open engines folder offers a fix: %s", p.Message)
	}
}

func TestEnsureStateMakesOnlyTheStateFolder(t *testing.T) {
	home := filepath.Join(t.TempDir(), "spork")
	l := Layout{Home: home}
	ops := folderOps{
		ownerOnly: false,
		mkdirAll:  os.MkdirAll,
	}
	if err := l.ensureState(ops); err != nil {
		t.Fatalf("ensureState: %v", err)
	}
	if _, err := os.Stat(l.StateDir()); err != nil {
		t.Errorf("the state folder was not made: %v", err)
	}
	for _, dir := range []string{l.RunDir(), l.EnginesDir(), l.ToolsDir(), l.RecipesDir(), l.LogsDir(), l.CacheDir(), l.HistoryDir()} {
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was made, want only the state folder", filepath.Base(dir))
		}
	}
}

func TestEnsureStateAcceptsAnOpenHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode bits of a folder are read on Linux; the fakes and the hardware tests cover Windows")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o777); err != nil {
		t.Fatal(err)
	}
	l := Layout{Home: home}
	if err := l.EnsureState(); err != nil {
		t.Fatalf("EnsureState of an open home: %v", err)
	}
	if _, err := os.Stat(l.StateDir()); err != nil {
		t.Errorf("the state folder was not made: %v", err)
	}
	if err := l.Ensure(); err == nil {
		t.Error("Ensure passed the open home that EnsureState accepted")
	}
}

func TestEnsureStateRefusesARelativeHome(t *testing.T) {
	err := Layout{Home: "relative"}.EnsureState()
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeHomeNotResolved {
		t.Errorf("error = %#v, want a Problem with the code %s", err, CodeHomeNotResolved)
	}
}
