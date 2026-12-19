package config

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeEnv returns a getenv that knows only the given names and values, so a
// test never reads the real environment.
func fakeEnv(pairs ...string) func(string) string {
	vars := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		vars[pairs[i]] = pairs[i+1]
	}
	return func(name string) string { return vars[name] }
}

func TestResolveHome(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  []string
		want string
	}{
		{
			name: "windows uses the local app data folder",
			goos: "windows",
			env:  []string{"LOCALAPPDATA", `C:\Users\ada\AppData\Local`},
			want: `C:\Users\ada\AppData\Local\Spork`,
		},
		{
			name: "windows: SPORK_HOME wins",
			goos: "windows",
			env:  []string{"SPORK_HOME", `D:\Kitchen\spork`, "LOCALAPPDATA", `C:\Users\ada\AppData\Local`},
			want: `D:\Kitchen\spork`,
		},
		{
			name: "windows: SPORK_HOME on a network share",
			goos: "windows",
			env:  []string{"SPORK_HOME", `\\pantry\share\spork`},
			want: `\\pantry\share\spork`,
		},
		{
			name: "windows: SPORK_HOME with forward slashes",
			goos: "windows",
			env:  []string{"SPORK_HOME", `D:/Kitchen/spork`},
			want: `D:/Kitchen/spork`,
		},
		{
			name: "windows: the join uses backslashes whatever the variable uses",
			goos: "windows",
			env:  []string{"LOCALAPPDATA", `C:/Users/ada/AppData/Local`},
			want: `C:\Users\ada\AppData\Local\Spork`,
		},
		{
			name: "windows: a separator at the end is not doubled",
			goos: "windows",
			env:  []string{"LOCALAPPDATA", `C:\Users\ada\AppData\Local\`},
			want: `C:\Users\ada\AppData\Local\Spork`,
		},
		{
			name: "windows: the root of a drive",
			goos: "windows",
			env:  []string{"LOCALAPPDATA", `E:\`},
			want: `E:\Spork`,
		},
		{
			name: "windows does not look at HOME or XDG_DATA_HOME",
			goos: "windows",
			env:  []string{"HOME", "/home/ada", "XDG_DATA_HOME", "/data/ada", "LOCALAPPDATA", `C:\Users\ada\AppData\Local`},
			want: `C:\Users\ada\AppData\Local\Spork`,
		},
		{
			name: "linux uses XDG_DATA_HOME",
			goos: "linux",
			env:  []string{"XDG_DATA_HOME", "/data/ada", "HOME", "/home/ada"},
			want: "/data/ada/spork",
		},
		{
			name: "linux falls back to HOME",
			goos: "linux",
			env:  []string{"HOME", "/home/ada"},
			want: "/home/ada/.local/share/spork",
		},
		{
			name: "linux passes over a relative XDG_DATA_HOME",
			goos: "linux",
			env:  []string{"XDG_DATA_HOME", "data", "HOME", "/home/ada"},
			want: "/home/ada/.local/share/spork",
		},
		{
			name: "linux: SPORK_HOME wins",
			goos: "linux",
			env:  []string{"SPORK_HOME", "/srv/spork", "XDG_DATA_HOME", "/data/ada", "HOME", "/home/ada"},
			want: "/srv/spork",
		},
		{
			name: "linux does not look at LOCALAPPDATA",
			goos: "linux",
			env:  []string{"LOCALAPPDATA", `C:\Users\ada\AppData\Local`, "HOME", "/home/ada"},
			want: "/home/ada/.local/share/spork",
		},
		{
			name: "linux: a separator at the end is not doubled",
			goos: "linux",
			env:  []string{"XDG_DATA_HOME", "/data/ada/"},
			want: "/data/ada/spork",
		},
		{
			name: "linux: HOME is the root",
			goos: "linux",
			env:  []string{"HOME", "/"},
			want: "/.local/share/spork",
		},
		{
			name: "macOS follows the rule of every other system",
			goos: "darwin",
			env:  []string{"HOME", "/Users/ada"},
			want: "/Users/ada/.local/share/spork",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveHome(fakeEnv(tt.env...), tt.goos)
			if err != nil {
				t.Fatalf("ResolveHome: %v", err)
			}
			if got != tt.want {
				t.Errorf("home = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveHomeErrors(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  []string
		// wantNames are the parts that the message must hold: the variables
		// it names, and a wrong value as the user wrote it.
		wantNames []string
	}{
		{"windows: nothing is set", "windows", nil, []string{"LOCALAPPDATA", "SPORK_HOME"}},
		{"windows: only the variables of other systems are set", "windows", []string{"HOME", "/home/ada", "XDG_DATA_HOME", "/data/ada"}, []string{"LOCALAPPDATA"}},
		{"windows: LOCALAPPDATA is relative", "windows", []string{"LOCALAPPDATA", `AppData\Local`}, []string{"LOCALAPPDATA", "SPORK_HOME", `"AppData\Local"`}},
		{"windows: SPORK_HOME is relative", "windows", []string{"SPORK_HOME", `Kitchen\spork`, "LOCALAPPDATA", `C:\Users\ada\AppData\Local`}, []string{"SPORK_HOME", `"Kitchen\spork"`}},
		{"windows: SPORK_HOME has no drive", "windows", []string{"SPORK_HOME", `\spork`}, []string{"SPORK_HOME"}},
		{"windows: SPORK_HOME is relative to a drive", "windows", []string{"SPORK_HOME", `D:spork`}, []string{"SPORK_HOME"}},
		{"windows: SPORK_HOME is a path of another system", "windows", []string{"SPORK_HOME", "/srv/spork"}, []string{"SPORK_HOME"}},
		{"linux: nothing is set", "linux", nil, []string{"HOME", "SPORK_HOME"}},
		{"linux: only the variable of Windows is set", "linux", []string{"LOCALAPPDATA", `C:\Users\ada\AppData\Local`}, []string{"HOME"}},
		{"linux: HOME is relative", "linux", []string{"HOME", "home/ada"}, []string{"HOME", "SPORK_HOME"}},
		{"linux: XDG_DATA_HOME is relative and HOME is not set", "linux", []string{"XDG_DATA_HOME", "data"}, []string{"HOME"}},
		{"linux: SPORK_HOME is relative", "linux", []string{"SPORK_HOME", "spork", "HOME", "/home/ada"}, []string{"SPORK_HOME"}},
		{"linux: SPORK_HOME is a path of another system", "linux", []string{"SPORK_HOME", `D:\Kitchen\spork`, "HOME", "/home/ada"}, []string{"SPORK_HOME"}},
		{"macOS: nothing is set", "darwin", nil, []string{"HOME"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveHome(fakeEnv(tt.env...), tt.goos)
			if err == nil {
				t.Fatalf("ResolveHome returned %q, want an error", got)
			}
			if got != "" {
				t.Errorf("home = %q with an error, want it empty", got)
			}
			var p Problem
			if !errors.As(err, &p) || p.Code != CodeHomeNotResolved {
				t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeHomeNotResolved)
			}
			for _, name := range tt.wantNames {
				if !strings.Contains(p.Message, name) {
					t.Errorf("message %q does not name %s", p.Message, name)
				}
			}
		})
	}
}

func TestIsAbs(t *testing.T) {
	tests := []struct {
		goos string
		path string
		want bool
	}{
		{"windows", `C:\Models`, true},
		{"windows", `C:/Models`, true},
		{"windows", `c:\`, true},
		{"windows", `\\pantry\share\models`, true},
		{"windows", `//pantry/share/models`, true},
		{"windows", `\\?\C:\Models`, true},
		{"windows", ``, false},
		{"windows", `Models`, false},
		{"windows", `.\Models`, false},
		{"windows", `\Models`, false},
		{"windows", `/models`, false},
		{"windows", `C:`, false},
		{"windows", `C:Models`, false},
		{"windows", `~\Models`, false},
		{"windows", `%USERPROFILE%\Models`, false},
		{"linux", "/", true},
		{"linux", "/models", true},
		{"linux", "", false},
		{"linux", "models", false},
		{"linux", "./models", false},
		{"linux", "~/models", false},
		{"linux", `C:\Models`, false},
		{"linux", `\\pantry\share`, false},
		{"darwin", "/Users/ada/models", true},
		{"darwin", "models", false},
	}
	for _, tt := range tests {
		if got := isAbs(tt.goos, tt.path); got != tt.want {
			t.Errorf("isAbs(%q, %q) = %v, want %v", tt.goos, tt.path, got, tt.want)
		}
	}
}

// The helpers stand in for path/filepath so that the rules of one system can
// run on another. On the system that runs the test they must give what
// path/filepath gives. CI shows that for Linux and the preflight for Windows.
func TestPathHelpersAgreeWithTheHost(t *testing.T) {
	paths := []string{"", "/", "/models", "//pantry/share", "models", "./models", "../models", "~/models", `C:\Models`}
	bases := []string{"/home/ada", "/data/ada/", "/"}
	if runtime.GOOS == "windows" {
		paths = []string{``, `C:\Models`, `C:/Models`, `c:\`, `\\pantry\share`, `\\pantry\share\models`, `//pantry/share/models`,
			`\\?\C:\Models`, `Models`, `.\Models`, `..\Models`, `\Models`, `/models`, `C:`, `C:Models`, `~\Models`}
		bases = []string{`C:\Users\ada\AppData\Local`, `C:\Users\ada\AppData\Local\`, `C:/Users/ada/AppData/Local`, `E:\`, `\\pantry\share\ada`}
	}
	for _, p := range paths {
		if got, want := isAbs(runtime.GOOS, p), filepath.IsAbs(p); got != want {
			t.Errorf("isAbs(%q) = %v, and filepath.IsAbs gives %v", p, got, want)
		}
	}
	for _, base := range bases {
		if got, want := joinPath(runtime.GOOS, base, "a", "b"), filepath.Join(base, "a", "b"); got != want {
			t.Errorf("joinPath(%q, a, b) = %q, and filepath.Join gives %q", base, got, want)
		}
	}
}
