package doctor

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// fakeEnv is an EnvFacts of fixed facts. A nil wsl means that the file does
// not exist.
type fakeEnv struct {
	wsl       []byte
	wslErr    error
	procs     []winsys.ProcessEntry
	procsErr  error
	listeners []winsys.TCPListener
	listenErr error
	vars      map[string]string
	home      string
	token     bool
	// cache is the loader cache. Nil means that the file does not exist.
	cache    []byte
	cacheErr error
	// files holds the paths that are regular files.
	files map[string]bool
	// versions holds the version names of each library path. A path that is
	// not in the map does not exist.
	versions    map[string][]string
	versionsErr error
	// links holds the base name that each path leads to. A path that is not
	// in the map gives an error.
	links map[string]string
}

// LinkTarget returns the fake base name that a path leads to.
func (f fakeEnv) LinkTarget(path string) (string, error) {
	name, ok := f.links[path]
	if !ok {
		return "", fs.ErrNotExist
	}
	return name, nil
}

// LoaderCache returns the fake loader cache.
func (f fakeEnv) LoaderCache() ([]byte, error) {
	if f.cacheErr != nil {
		return nil, f.cacheErr
	}
	if f.cache == nil {
		return nil, fs.ErrNotExist
	}
	return f.cache, nil
}

// FileExists reports whether the fake holds the path as a file.
func (f fakeEnv) FileExists(path string) bool { return f.files[path] }

// LibraryVersions returns the fake version names of a path.
func (f fakeEnv) LibraryVersions(path string) ([]string, error) {
	if f.versionsErr != nil {
		return nil, f.versionsErr
	}
	names, ok := f.versions[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return names, nil
}

func (f fakeEnv) WSLConfig() ([]byte, error) {
	if f.wslErr != nil {
		return nil, f.wslErr
	}
	if f.wsl == nil {
		return nil, fs.ErrNotExist
	}
	return f.wsl, nil
}
func (f fakeEnv) Processes() ([]winsys.ProcessEntry, error) { return f.procs, f.procsErr }
func (f fakeEnv) Listeners() ([]winsys.TCPListener, error)  { return f.listeners, f.listenErr }
func (f fakeEnv) Getenv(name string) string                 { return f.vars[name] }
func (f fakeEnv) UserHomeDir() (string, error) {
	if f.home == "" {
		return "", errors.New("example: no user's folder")
	}
	return f.home, nil
}
func (f fakeEnv) HubToken() bool { return f.token }

// memoryOf returns a memory reader of a machine whose Windows sees total bytes.
func memoryOf(total uint64) func() (winsys.MemoryStatus, error) {
	return func() (winsys.MemoryStatus, error) { return winsys.MemoryStatus{PhysicalTotalBytes: total}, nil }
}

// wslRuns is a process table in which the WSL virtual machine runs.
var wslRuns = []winsys.ProcessEntry{{PID: 40, Exe: "vmmemWSL"}, {PID: 41, Exe: "example.exe"}}

// wslUTF16 encodes a text as a UTF-16 LE settings file with a byte order mark.
func wslUTF16(text string) []byte {
	buf := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(text)) {
		buf = binary.LittleEndian.AppendUint16(buf, u)
	}
	return buf
}

func TestWSLMemoryLimit(t *testing.T) {
	cases := []struct {
		name    string
		in      []byte
		want    int64
		set     bool
		wantErr bool
	}{
		{name: "gigabytes", in: []byte("[wsl2]\nmemory=20GB\n"), want: 20 << 30, set: true},
		{name: "case and comment", in: []byte("[WSL2]\r\nMemory = 8GB # a comment\r\n"), want: 8 << 30, set: true},
		{name: "other key", in: []byte("[wsl2]\nprocessors=4\n"), set: false},
		{name: "other section", in: []byte("[experimental]\nmemory=4GB\n"), set: false},
		{name: "before any section", in: []byte("memory=4GB\n[wsl2]\n"), set: false},
		{name: "megabytes", in: []byte("[wsl2]\nmemory=512MB\n"), want: 512 << 20, set: true},
		{name: "quoted", in: []byte("[wsl2]\nmemory=\"4GB\"\n"), want: 4 << 30, set: true},
		{name: "fraction", in: []byte("[wsl2]\nmemory=2.5G\n"), want: int64(2.5 * float64(1<<30)), set: true},
		{name: "not a size", in: []byte("[wsl2]\nmemory=lots\n"), set: true, wantErr: true},
		{name: "unknown unit", in: []byte("[wsl2]\nmemory=4XB\n"), set: true, wantErr: true},
		{name: "utf-8 byte order mark", in: []byte("\ufeff[wsl2]\nmemory=6GB\n"), want: 6 << 30, set: true},
		{name: "utf-16", in: wslUTF16("[wsl2]\r\nmemory=20GB\r\n"), want: 20 << 30, set: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, set, err := wslMemoryLimit(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %v", err, tc.wantErr)
			}
			if set != tc.set {
				t.Errorf("set = %v, want %v", set, tc.set)
			}
			if got != tc.want {
				t.Errorf("limit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestEnvWSL(t *testing.T) {
	cases := []struct {
		name     string
		env      fakeEnv
		noMemory bool
		want     apitypes.DoctorStatus
		summary  string
		evidence map[string]string
		absent   string
	}{
		{
			name: "runs with a limit above half the RAM",
			env:  fakeEnv{procs: wslRuns, wsl: []byte("[wsl2]\nmemory=20GB\n")},
			want: apitypes.DoctorWarn, summary: "leaves Windows",
		},
		{
			name: "does not run with a limit above half the RAM",
			env:  fakeEnv{procs: []winsys.ProcessEntry{{PID: 41, Exe: "example.exe"}}, wsl: []byte("[wsl2]\nmemory=20GB\n")},
			want: apitypes.DoctorInfo,
		},
		{
			name:     "runs with no file, so the default applies",
			env:      fakeEnv{procs: wslRuns},
			want:     apitypes.DoctorOK,
			evidence: map[string]string{"memory limit": "default"},
		},
		{
			name: "runs with a limit below half the RAM",
			env:  fakeEnv{procs: wslRuns, wsl: []byte("[wsl2]\nmemory=8GB\n")},
			want: apitypes.DoctorOK,
		},
		{
			name: "does not run and has no file",
			env:  fakeEnv{},
			want: apitypes.DoctorOK, summary: "WSL does not run now.",
		},
		{
			name: "runs with an unreadable limit",
			env:  fakeEnv{procs: wslRuns, wsl: []byte("[wsl2]\nmemory=lots\n")},
			want: apitypes.DoctorInfo, evidence: map[string]string{"memory limit": "not readable"},
		},
		{
			name: "runs and the settings file cannot be read",
			env:  fakeEnv{procs: wslRuns, wslErr: errors.New("example: access denied")},
			want: apitypes.DoctorInfo, absent: "access denied",
		},
		{
			name: "the process table is not Windows",
			env:  fakeEnv{procsErr: winsys.ErrUnsupported},
			want: apitypes.DoctorInfo,
		},
		{
			name:     "no reader of the RAM",
			env:      fakeEnv{procs: wslRuns, wsl: []byte("[wsl2]\nmemory=20GB\n")},
			noMemory: true,
			want:     apitypes.DoctorInfo, summary: "cannot tell what the memory limit leaves",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var memory func() (winsys.MemoryStatus, error)
			if !tc.noMemory {
				memory = memoryOf(30 << 30)
			}
			r := envWSL(tc.env, memory).Run(context.Background())
			if r.Status != tc.want {
				t.Errorf("status = %v, want %v (summary %q)", r.Status, tc.want, r.Summary)
			}
			if tc.summary != "" && !strings.Contains(r.Summary, tc.summary) {
				t.Errorf("summary %q does not contain %q", r.Summary, tc.summary)
			}
			for label, want := range tc.evidence {
				found := false
				for _, e := range r.Evidence {
					if e.Label == label && strings.Contains(e.Value, want) {
						found = true
					}
				}
				if !found {
					t.Errorf("no evidence %q with %q in %+v", label, want, r.Evidence)
				}
			}
			if tc.absent != "" && strings.Contains(resultText(r), tc.absent) {
				t.Errorf("result shows %q", tc.absent)
			}
		})
	}

	t.Run("a warning names FN-10 and the limit", func(t *testing.T) {
		r := envWSL(fakeEnv{procs: wslRuns, wsl: []byte("[wsl2]\nmemory=20GB\n")}, memoryOf(30<<30)).Run(context.Background())
		if r.FieldNote != "FN-10" {
			t.Errorf("FieldNote = %q, want FN-10", r.FieldNote)
		}
		if !strings.Contains(r.Summary, sizeText(20<<30)) {
			t.Errorf("summary %q does not show the limit %s", r.Summary, sizeText(20<<30))
		}
	})

	t.Run("no reader of the environment", func(t *testing.T) {
		if r := envWSL(nil, nil).Run(context.Background()); r.Status != apitypes.DoctorInfo {
			t.Errorf("status = %v, want info", r.Status)
		}
	})
}

func TestEnvPorts(t *testing.T) {
	cfg := config.Default()
	procs := []winsys.ProcessEntry{{PID: 10, Exe: "other.exe"}, {PID: 20, Exe: "ollama.exe"}, {PID: 30, Exe: "llama-server.exe"}}
	listen := func(port uint16, pid uint32) []winsys.TCPListener {
		return []winsys.TCPListener{{Address: mustAddr("127.0.0.1"), Port: port, PID: pid}}
	}
	ports := func(p ...int) func(context.Context) []int {
		return func(context.Context) []int { return p }
	}
	cases := []struct {
		name        string
		env         *fakeEnv
		daemon      func(context.Context) []int
		engine      func(context.Context) []int
		want        apitypes.DoctorStatus
		summary     string
		evidence    []apitypes.DoctorEvidence
		explanation string
	}{
		{
			name:        "another program on the control port",
			env:         &fakeEnv{procs: procs, listeners: listen(8765, 10)},
			want:        apitypes.DoctorInfo,
			evidence:    []apitypes.DoctorEvidence{{Label: "port 8765", Value: "other.exe, the control port of Spork"}},
			explanation: "spork config set",
		},
		{
			name:   "the control port is held by the daemon",
			env:    &fakeEnv{procs: procs, listeners: listen(8765, 10)},
			daemon: ports(8765),
			want:   apitypes.DoctorOK,
		},
		{
			name: "ollama on its default port, over IPv4 and IPv6",
			env: &fakeEnv{procs: procs, listeners: []winsys.TCPListener{
				{Address: mustAddr("0.0.0.0"), Port: 11434, PID: 20},
				{Address: mustAddr("::"), Port: 11434, PID: 20},
			}},
			want:        apitypes.DoctorInfo,
			evidence:    []apitypes.DoctorEvidence{{Label: "port 11434", Value: "ollama.exe, the default port of Ollama"}},
			explanation: "Close it",
		},
		{
			name:   "an engine of Spork on the engine range",
			env:    &fakeEnv{procs: procs, listeners: listen(7781, 30)},
			engine: ports(7781),
			want:   apitypes.DoctorOK,
		},
		{
			name: "the engine range is not watched without the engine ports",
			env:  &fakeEnv{procs: procs, listeners: listen(7781, 30)},
			want: apitypes.DoctorOK,
		},
		{
			name:     "another program on the engine range",
			env:      &fakeEnv{procs: procs, listeners: listen(7781, 30)},
			engine:   ports(),
			want:     apitypes.DoctorInfo,
			evidence: []apitypes.DoctorEvidence{{Label: "port 7781", Value: "llama-server.exe, a port of the engine range of Spork"}},
		},
		{
			name: "a program that the process table does not know",
			env:  &fakeEnv{procs: procs, listeners: listen(8080, 99)},
			want: apitypes.DoctorInfo,
			evidence: []apitypes.DoctorEvidence{{Label: "port 8080",
				Value: "an unknown program, the default port of the llama.cpp server"}},
		},
		{
			name: "a port that the check does not watch",
			env:  &fakeEnv{procs: procs, listeners: listen(5000, 10)},
			want: apitypes.DoctorOK,
		},
		{
			name: "the table of ports is not Windows",
			env:  &fakeEnv{procs: procs, listenErr: winsys.ErrUnsupported},
			want: apitypes.DoctorInfo, summary: "Not checked",
		},
		{
			name: "the table of ports cannot be read",
			env:  &fakeEnv{procs: procs, listenErr: errors.New("example")},
			want: apitypes.DoctorInfo,
		},
		{
			name: "no reader of the environment",
			env:  nil,
			want: apitypes.DoctorInfo,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var env EnvFacts
			if tc.env != nil {
				env = *tc.env
			}
			r := envPorts(env, cfg, tc.daemon, tc.engine).Run(context.Background())
			if r.Status != tc.want {
				t.Errorf("status = %v, want %v (summary %q)", r.Status, tc.want, r.Summary)
			}
			if tc.summary != "" && !strings.HasPrefix(r.Summary, tc.summary) {
				t.Errorf("summary %q does not start with %q", r.Summary, tc.summary)
			}
			if tc.evidence != nil && !reflect.DeepEqual(r.Evidence, tc.evidence) {
				t.Errorf("evidence = %+v, want %+v", r.Evidence, tc.evidence)
			}
			if tc.explanation != "" && !strings.Contains(r.Explanation, tc.explanation) {
				t.Errorf("explanation %q does not contain %q", r.Explanation, tc.explanation)
			}
			if text := resultText(r); strings.ContainsAny(text, `\/`) {
				t.Errorf("result %q shows a path", text)
			}
		})
	}
}

// mustAddr parses an IP address in a test.
func mustAddr(s string) netip.Addr {
	return netip.MustParseAddr(s)
}

func TestHubCacheFolder(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		name string
		env  fakeEnv
		want string
	}{
		{name: "HF_HUB_CACHE", env: fakeEnv{vars: map[string]string{"HF_HUB_CACHE": filepath.Join(base, "a")}}, want: filepath.Join(base, "a")},
		{name: "HUGGINGFACE_HUB_CACHE", env: fakeEnv{vars: map[string]string{"HUGGINGFACE_HUB_CACHE": filepath.Join(base, "b")}}, want: filepath.Join(base, "b")},
		{name: "HF_HOME", env: fakeEnv{vars: map[string]string{"HF_HOME": filepath.Join(base, "c")}}, want: filepath.Join(base, "c", "hub")},
		{name: "XDG_CACHE_HOME", env: fakeEnv{vars: map[string]string{"XDG_CACHE_HOME": filepath.Join(base, "d")}}, want: filepath.Join(base, "d", "huggingface", "hub")},
		{name: "the user's folder", env: fakeEnv{home: base}, want: filepath.Join(base, ".cache", "huggingface", "hub")},
		{name: "a relative HF_HOME is skipped", env: fakeEnv{vars: map[string]string{"HF_HOME": "relative"}, home: base},
			want: filepath.Join(base, ".cache", "huggingface", "hub")},
		{name: "nothing", env: fakeEnv{}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hubCacheFolder(tc.env); got != tc.want {
				t.Errorf("hubCacheFolder = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEnvHF(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "one.bin"), 100)
	writeFile(t, filepath.Join(dir, "two.bin"), 200)

	t.Run("a cache with a token", func(t *testing.T) {
		env := fakeEnv{vars: map[string]string{"HF_HUB_CACHE": dir}, token: true}
		r := envHF(env, nil).Run(context.Background())
		if r.Status != apitypes.DoctorInfo {
			t.Fatalf("status = %v, want info", r.Status)
		}
		got := map[string]string{}
		for _, e := range r.Evidence {
			got[e.Label] = e.Value
		}
		if got["token"] != "present" {
			t.Errorf("token = %q, want present", got["token"])
		}
		if got["cache folder"] != dir {
			t.Errorf("cache folder = %q, want %q", got["cache folder"], dir)
		}
		if got["files"] != "2" {
			t.Errorf("files = %q, want 2", got["files"])
		}
		if got["size on disk"] == "" || strings.Contains(got["size on disk"], "at least") {
			t.Errorf("size on disk = %q, want a complete size", got["size on disk"])
		}
	})

	t.Run("no token", func(t *testing.T) {
		env := fakeEnv{vars: map[string]string{"HF_HUB_CACHE": dir}}
		r := envHF(env, nil).Run(context.Background())
		found := false
		for _, e := range r.Evidence {
			if e.Label == "token" && e.Value == "none" {
				found = true
			}
		}
		if !found {
			t.Errorf("evidence %+v has no token none", r.Evidence)
		}
	})

	t.Run("no cache", func(t *testing.T) {
		env := fakeEnv{vars: map[string]string{"HF_HUB_CACHE": filepath.Join(t.TempDir(), "missing")}}
		r := envHF(env, nil).Run(context.Background())
		if r.Status != apitypes.DoctorInfo || r.Summary != "This machine has no Hugging Face cache." {
			t.Errorf("result = %v %q, want info and no cache", r.Status, r.Summary)
		}
	})

	t.Run("no folder to find", func(t *testing.T) {
		r := envHF(fakeEnv{}, nil).Run(context.Background())
		if r.Status != apitypes.DoctorInfo || !strings.Contains(r.Summary, "cannot find") {
			t.Errorf("result = %v %q, want info that cannot find the folder", r.Status, r.Summary)
		}
	})

	t.Run("no reader of the environment", func(t *testing.T) {
		if r := envHF(nil, nil).Run(context.Background()); r.Status != apitypes.DoctorInfo {
			t.Errorf("status = %v, want info", r.Status)
		}
	})
}

// homeAccessOf is a HomeAccess with the home, engines and tools folders given
// in that order.
func homeAccessOf(home, engines, tools config.FolderAccess) config.HomeAccess {
	home.Role, engines.Role, tools.Role = config.RoleHome, config.RoleEngines, config.RoleTools
	return config.HomeAccess{Folders: []config.FolderAccess{home, engines, tools}}
}

// privateFolder is a folder that the rule finds private.
var privateFolder = config.FolderAccess{}

// notMade is a folder that does not exist yet.
var notMade = config.FolderAccess{Err: &fs.PathError{Op: "stat", Path: "folder", Err: fs.ErrNotExist}}

func TestHomeAccessCheck(t *testing.T) {
	changeByOwner := config.FolderAccess{Open: config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOwner, Right: config.RightChange}}}
	changeByOther := config.FolderAccess{Open: config.Openness{Change: true, Read: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}}
	readByOther := config.FolderAccess{Open: config.Openness{Read: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightRead}}}
	unknown := config.FolderAccess{Err: errors.New("read access list: access is denied")}
	tests := []struct {
		name    string
		access  config.HomeAccess
		readErr error
		status  apitypes.DoctorStatus
		summary string
	}{
		{"private folders", homeAccessOf(privateFolder, notMade, notMade), nil, apitypes.DoctorOK, "Other accounts cannot change files in the home directory."},
		{"the home open to change by its owner", homeAccessOf(changeByOwner, notMade, notMade), nil, apitypes.DoctorFail, "Other accounts can change files in the home directory."},
		{"the home open to change by another account", homeAccessOf(changeByOther, privateFolder, privateFolder), nil, apitypes.DoctorFail, "Other accounts can change files in the home directory."},
		{"the engines folder open to change", homeAccessOf(privateFolder, changeByOther, privateFolder), nil, apitypes.DoctorFail, "Other accounts can change files in the engines folder."},
		{"the tools folder open to change", homeAccessOf(privateFolder, privateFolder, changeByOther), nil, apitypes.DoctorFail, "Other accounts can change files in the tools folder."},
		{"a change beats a read in another folder", homeAccessOf(readByOther, privateFolder, changeByOther), nil, apitypes.DoctorFail, "Other accounts can change files in the tools folder."},
		{"the home open to reading", homeAccessOf(readByOther, notMade, notMade), nil, apitypes.DoctorWarn, "Other accounts can read files in the home directory."},
		{"the engines folder open to reading", homeAccessOf(privateFolder, readByOther, notMade), nil, apitypes.DoctorWarn, "Other accounts can read files in the engines folder."},
		{"a folder that cannot be read", homeAccessOf(unknown, notMade, notMade), nil, apitypes.DoctorWarn, "Spork cannot read the access list of the home directory."},
		{"a folder that cannot be read, beside an open one", homeAccessOf(changeByOther, unknown, notMade), nil, apitypes.DoctorFail, "Other accounts can change files in the home directory."},
		{"the home not made yet", homeAccessOf(notMade, notMade, notMade), nil, apitypes.DoctorInfo, "The home directory does not exist yet."},
		{"a volume that keeps no access lists", homeAccessOf(config.FolderAccess{Open: changeByOther.Open, NoAccessLists: true}, notMade, notMade), nil, apitypes.DoctorFail, "Other accounts can change files in the home directory."},
		{"the reader fails", config.HomeAccess{}, errors.New("a relative home"), apitypes.DoctorWarn, "Spork cannot tell who can change the home directory."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := func(config.Layout) (config.HomeAccess, error) { return tt.access, tt.readErr }
			r := homeAccess(config.Layout{Home: t.TempDir()}, read, nil).Run(context.Background())
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s (%s)", r.Status, tt.status, r.Summary)
			}
			if r.Summary != tt.summary {
				t.Errorf("summary = %q, want %q", r.Summary, tt.summary)
			}
			if r.Status != apitypes.DoctorOK && r.Explanation == "" {
				t.Errorf("a %s finding has no next step", r.Status)
			}
			if r.Status != apitypes.DoctorOK && strings.HasPrefix(r.Summary, "Other accounts can") && !strings.Contains(r.Explanation, "SPORK_HOME") && !strings.Contains(r.Explanation, "NTFS") {
				t.Errorf("the explanation of the finding = %q, want the next step with SPORK_HOME", r.Explanation)
			}
			if r.Status == apitypes.DoctorFail && !strings.Contains(r.Explanation, "does not start") {
				t.Errorf("the explanation of the fail = %q, want it to say that Spork does not start", r.Explanation)
			}
		})
	}
}

// The evidence names the holder of a right in words, never an account name or
// a SID.
func TestHomeAccessEvidenceNamesNoAccount(t *testing.T) {
	open := config.FolderAccess{Open: config.Openness{Change: true, Reason: config.Reason{Holder: config.HolderOther, Right: config.RightChange}}}
	read := func(config.Layout) (config.HomeAccess, error) { return homeAccessOf(open, notMade, notMade), nil }
	r := homeAccess(config.Layout{Home: t.TempDir()}, read, nil).Run(context.Background())
	for _, e := range r.Evidence {
		if strings.Contains(e.Value, "S-1-") || strings.Contains(e.Value, "\\") {
			t.Errorf("evidence %s = %q names an account or a path", e.Label, e.Value)
		}
	}
	if len(r.Evidence) == 0 {
		t.Error("the result has no evidence")
	}
}

// TestHomeAccessOnAHomeThatSparkMade checks the check on a home that Ensure made
// in a temporary folder. The home is private, so the check is calm.
func TestHomeAccessOnAHomeThatSparkMade(t *testing.T) {
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "spork")}
	if err := layout.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	r := homeAccess(layout, config.CheckHomeAccess, nil).Run(context.Background())
	if r.Status != apitypes.DoctorOK {
		t.Errorf("status = %s, want ok (%s): %+v", r.Status, r.Summary, r.Evidence)
	}
}

// TestHomeAccessOnAnOpenFolderLeavesItAsItWas makes an open folder of the test,
// on Linux only, and checks that the check reports it and changes no mode.
func TestHomeAccessOnAnOpenFolderLeavesItAsItWas(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode of a folder is set on Linux; Windows is covered by the access list tests")
	}
	home := filepath.Join(t.TempDir(), "spork")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	layout := config.Layout{Home: home}
	for _, tt := range []struct {
		mode   os.FileMode
		status apitypes.DoctorStatus
	}{
		{0o777, apitypes.DoctorFail},
		{0o755, apitypes.DoctorWarn},
		{0o700, apitypes.DoctorOK}, // engines and tools are not made yet, so they are not findings
	} {
		if err := os.Chmod(home, tt.mode); err != nil {
			t.Fatal(err)
		}
		r := homeAccess(layout, config.CheckHomeAccess, nil).Run(context.Background())
		if r.Status != tt.status {
			t.Errorf("mode %o: status = %s, want %s (%s)", tt.mode, r.Status, tt.status, r.Summary)
		}
		info, err := os.Stat(home)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != tt.mode {
			t.Errorf("the check changed the mode to %o, want %o", info.Mode().Perm(), tt.mode)
		}
	}
}
