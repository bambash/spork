package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bambash/spork/internal/winsys"
)

// writeConfig puts text in a config file in a new folder and returns its
// path.
func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// everySettingChanged returns a config in which no setting has its default.
// It walks the struct, so a setting that is added later is covered too.
func everySettingChanged(t *testing.T) Config {
	t.Helper()
	cfg := Default()
	for _, s := range settings(&cfg) {
		switch v := s.value.Interface().(type) {
		case int:
			s.value.SetInt(int64(v + 1))
		case bool:
			s.value.SetBool(!v)
		case string:
			s.value.SetString(v + "-changed")
		case []string:
			s.value.Set(reflect.ValueOf(append(v, "first entry", "second entry")))
		default:
			t.Fatalf("%s has a type that the test does not know", s.key)
		}
	}
	return cfg
}

func TestLoadMissingFileGivesTheDefaults(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{
		filepath.Join(dir, "config.toml"),
		filepath.Join(dir, "no-such-folder", "config.toml"),
	} {
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load(%s): %v", path, err)
		}
		if !reflect.DeepEqual(cfg, Default()) {
			t.Errorf("Load(%s) = %+v, want the defaults", path, cfg)
		}
	}
}

func TestLoadSetsOnlyTheKeysOfTheFile(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n\n[ui]\ntheme = \"linen\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Default()
	want.Gateway.Port = 9000
	want.UI.Theme = ThemeLinen
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("Load = %+v\nwant   %+v", cfg, want)
	}
}

// TestLoadControlPortDefault checks the default port of the control listener:
// a file without the key gets 8765, and a file that sets the key keeps it.
func TestLoadControlPortDefault(t *testing.T) {
	tests := []struct {
		name string
		text string
		want int
	}{
		{"no file", "", 8765},
		{"a file without the key", "[gateway]\nport = 9000\n", 8765},
		{"a file that sets the old port", "[control]\nport = 7776\n", 7776},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if tt.text != "" {
				path = writeConfig(t, tt.text)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Control.Port != tt.want {
				t.Errorf("control.port = %d, want %d", cfg.Control.Port, tt.want)
			}
		})
	}
}

func TestLoadAcceptsTheFormsOfTOML(t *testing.T) {
	want := Default()
	want.Gateway.Port = 9000
	want.Gateway.LAN = true
	want.Models.ExtraDirs = []string{`D:\Pantry`, "/srv/models"}

	tests := []struct {
		name string
		text string
	}{
		{"tables", "[gateway]\nport = 9000\nlan = true\n\n[models]\nextra_dirs = ['D:\\Pantry', \"/srv/models\"]\n"},
		{"dotted keys", "gateway.port = 9000\ngateway.lan = true\nmodels.extra_dirs = ['D:\\Pantry', '/srv/models']\n"},
		{"inline tables", "gateway = { port = 9000, lan = true }\nmodels = { extra_dirs = ['D:\\Pantry', '/srv/models'] }\n"},
		{"Windows line ends", "[gateway]\r\nport = 9000\r\nlan = true\r\n\r\n[models]\r\nextra_dirs = ['D:\\Pantry', '/srv/models']\r\n"},
		{"a UTF-8 mark at the start", "\xEF\xBB\xBF[gateway]\nport = 9000\nlan = true\n[models]\nextra_dirs = ['D:\\Pantry', '/srv/models']\n"},
		{"comments and a list over several lines", "# mine\n[gateway] # the door\nport = 9000\nlan = true\n[models]\nextra_dirs = [\n  'D:\\Pantry',\n  '/srv/models',\n]\n"},
		{"doubled backslashes in double quotes", "[gateway]\nport = 9000\nlan = true\n[models]\nextra_dirs = [\"D:\\\\Pantry\", '/srv/models']\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, tt.text))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(cfg, want) {
				t.Errorf("Load = %+v\nwant   %+v", cfg, want)
			}
		})
	}
}

func TestLoadFilesThatSetNothing(t *testing.T) {
	for name, text := range map[string]string{
		"empty":             "",
		"only a comment":    "# nothing here\n",
		"an empty table":    "[gateway]\n",
		"an empty list":     "[models]\nextra_dirs = []\n",
		"only a UTF-8 mark": "\xEF\xBB\xBF",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, text))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(cfg, Default()) {
				t.Errorf("Load = %+v, want the defaults", cfg)
			}
		})
	}
}

func TestLoadRefusesWhatIsNotASetting(t *testing.T) {
	tests := []struct {
		name string
		text string
		// want are the parts that the message must hold: the key, the line
		// and the key that was meant.
		want []string
	}{
		{
			name: "a mistyped key",
			text: "[gateway]\nhost = \"127.0.0.1\"\nprot = 9000\n",
			want: []string{`"gateway.prot"`, "line 3", "did you mean gateway.port?"},
		},
		{
			name: "a key that nothing is close to",
			text: "# c\n\n[gateway]\ncolour = \"red\"\n",
			want: []string{`"gateway.colour"`, "line 4", "did you mean gateway.host, gateway.port, gateway.lan, gateway.load_on_demand, gateway.on_demand_engines?"},
		},
		{
			name: "a mistyped section",
			text: "[gatway]\nport = 9000\n",
			want: []string{`"gatway"`, "line 1", "gateway.port"},
		},
		{
			name: "a key outside every section",
			text: "port = 9000\n",
			want: []string{`"port"`, "line 1", "control.port, gateway.port"},
		},
		{
			name: "a section that does not exist",
			text: "[gateway]\nport = 9000\n\n[secrets]\ntoken = \"x\"\n",
			want: []string{`"secrets"`, "line 4"},
		},
		{
			name: "every unknown key is listed",
			text: "[gateway]\nprot = 9000\n\n[models]\ndirr = 'x'\n",
			want: []string{`"gateway.prot" on line 2`, `"models.dirr" on line 5`, "did you mean models.dir?"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.text)
			cfg, err := Load(path)
			wantInvalidFile(t, cfg, err, path, tt.want...)
		})
	}
}

func TestLoadRefusesAWrongType(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "a string for a number",
			text: "[gateway]\n\nport = \"9000\"\n",
			want: []string{"gateway.port on line 3", "must be a whole number", "the file has a string in quotes"},
		},
		{
			name: "a number for a switch",
			text: "[gateway]\nlan = 1\n",
			want: []string{"gateway.lan on line 2", "must be true or false", "the file has a whole number"},
		},
		{
			name: "a fraction for a number",
			text: "[engines]\nport_min = 7781.5\n",
			want: []string{"engines.port_min on line 2", "must be a whole number", "a number with a fraction"},
		},
		{
			name: "a switch for a string",
			text: "ui.theme = true\n",
			want: []string{"ui.theme on line 1", "must be a string in quotes", "the file has true or false"},
		},
		{
			name: "a string for a list",
			text: "[models]\ndir = '/srv/models'\nextra_dirs = '/srv/more'\n",
			want: []string{"models.extra_dirs on line 3", "must be a list of strings", "the file has a string in quotes"},
		},
		{
			name: "a list of numbers for a list of strings",
			text: "[models]\nextra_dirs = [1, 2]\n",
			want: []string{"models.extra_dirs on line 2", "must be a list of strings", "values that are not strings"},
		},
		{
			name: "a date for a number",
			text: "[history]\nretention_days = 2026-12-18\n",
			want: []string{"history.retention_days on line 2", "must be a whole number", "a date or a time"},
		},
		{
			name: "a value for a section",
			text: "gateway = 9000\n",
			want: []string{"gateway on line 1", "must be a table of settings", "the file has a whole number"},
		},
		{
			name: "a table for a value",
			text: "[gateway.port]\nnumber = 9000\n",
			want: []string{"gateway.port on line 1", "must be a whole number", "the file has a table of settings"},
		},
		{
			name: "double brackets for a section",
			text: "[[gateway]]\nport = 9000\n",
			want: []string{"gateway on line 1", "must be a table of settings", "the file has a list of tables"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.text)
			cfg, err := Load(path)
			wantInvalidFile(t, cfg, err, path, tt.want...)
		})
	}
}

func TestLoadRefusesBrokenTOML(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "a table name that does not close",
			text: "[gateway\nport = 9000\n",
			want: []string{"line 1"},
		},
		{
			name: "a value without quotes",
			text: "[ui]\n\ntheme = linen\n",
			want: []string{"line 3"},
		},
		{
			name: "a key that is set twice",
			text: "[gateway]\nport = 9000\nport = 9001\n",
			want: []string{"line 3", "port"},
		},
		{
			name: "a number too large for any setting",
			text: "[gateway]\nport = 99999999999999999999\n",
			want: []string{"line 2"},
		},
		{
			name: "a Windows path in double quotes",
			text: "[models]\ndir = \"D:\\Models\"\n",
			want: []string{"line 2", "escape", "single quotes"},
		},
		{
			name: "a Windows path with a user folder in double quotes",
			text: "[models]\ndir = \"C:\\Users\\ada\\models\"\n",
			want: []string{"line 2", "escape", "single quotes"},
		},
		{
			name: "bytes that are not UTF-8",
			text: "[models]\ndir = '\xff\xfe'\n",
			want: []string{"line 2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.text)
			cfg, err := Load(path)
			wantInvalidFile(t, cfg, err, path, tt.want...)
		})
	}
}

func TestLoadSaysThatAFileIsUTF16(t *testing.T) {
	for name, text := range map[string]string{
		"little endian": "\xFF\xFE[\x00g\x00a\x00t\x00e\x00w\x00a\x00y\x00]\x00\r\x00\n\x00",
		"big endian":    "\xFE\xFF\x00[\x00g\x00a\x00t\x00e\x00w\x00a\x00y\x00]\x00\r\x00\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, text)
			cfg, err := Load(path)
			wantInvalidFile(t, cfg, err, path, "UTF-16", "UTF-8")
		})
	}
}

// wantInvalidFile checks that Load refused a file with a Problem that names
// the file and holds every wanted part, on one line.
func wantInvalidFile(t *testing.T, cfg Config, err error, path string, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("Load accepted the file and returned %+v", cfg)
	}
	if !reflect.DeepEqual(cfg, Config{}) {
		t.Errorf("Load returned %+v with an error, want the zero value", cfg)
	}
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeInvalidFile {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeInvalidFile)
	}
	msg := err.Error()
	for _, part := range append([]string{path}, want...) {
		if !strings.Contains(msg, part) {
			t.Errorf("message does not hold %q:\n%s", part, msg)
		}
	}
	if strings.ContainsAny(msg, "\r\n") {
		t.Errorf("message has more than one line:\n%s", msg)
	}
	// The words of the Go program must not reach the user.
	for _, leak := range []string{"struct", "config.", "toml:"} {
		if strings.Contains(strings.TrimPrefix(msg, path), leak) {
			t.Errorf("message holds %q, which is not a word of the settings:\n%s", leak, msg)
		}
	}
}

func TestLoadReportsAFileItCannotRead(t *testing.T) {
	// A folder with the name of the file cannot be read as a file, on every
	// system and for every user.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err == nil {
		t.Fatalf("Load read a folder and returned %+v", cfg)
	}
	if !reflect.DeepEqual(cfg, Config{}) {
		t.Errorf("Load returned %+v with an error, want the zero value", cfg)
	}
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileUnreadable {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileUnreadable)
	}
	want := "Spork cannot read the config file " + path + ": it is a folder, not a file. Rename or move the folder."
	if p.Message != want || err.Error() != want {
		t.Errorf("message = %q and text = %q\nwant %q", p.Message, err.Error(), want)
	}
	if p.Key != "" {
		t.Errorf("Key = %q, want none: the problem is not about one setting", p.Key)
	}
	// The error of the system stays in the chain for a caller that asks.
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		t.Errorf("the chain of %#v does not hold the error of the system", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Error("the error says that the file does not exist")
	}
}

// The hint about the rights of the account shows for a refusal of the system
// and for nothing else. No test can make the system refuse on every system
// and for every user, so the errors here are made by hand.
func TestUnreadableAndUnwritable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	refused := &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
	busy := &fs.PathError{Op: "open", Path: path, Err: errors.New("the file is in use")}
	tests := []struct {
		name  string
		err   error
		code  string
		cause error
		want  string
	}{
		{
			"a read that the system refuses",
			unreadable(path, refused), CodeFileUnreadable, refused,
			"Spork cannot read the config file " + path + ": permission denied. Check that your account can read the file.",
		},
		{
			"a read that fails for another reason",
			unreadable(path, busy), CodeFileUnreadable, busy,
			"Spork cannot read the config file " + path + ": the file is in use.",
		},
		{
			"a write that the system refuses",
			unwritable(path, systemReason(refused), refused), CodeFileUnwritable, refused,
			"Spork cannot write the config file " + path + ": permission denied. The file is as it was. Check that the file is not read-only and that your account can write to its folder.",
		},
		{
			"a write that fails for another reason",
			unwritable(path, systemReason(busy), busy), CodeFileUnwritable, busy,
			"Spork cannot write the config file " + path + ": the file is in use. The file is as it was.",
		},
		{
			"settings that cannot be written",
			unwritable(path, "the settings do not read back as they were written", nil), CodeFileUnwritable, nil,
			"Spork cannot write the config file " + path + ": the settings do not read back as they were written. The file is as it was.",
		},
		{
			"a lock held past the wait",
			lockBusy(path, 5*time.Second, winsys.ErrLockHeld), CodeFileBusy, winsys.ErrLockHeld,
			"Spork cannot change the config file " + path + ": another change of it still runs after 5s. The file is as it was. Try again.",
		},
	}
	for _, tt := range tests {
		var p Problem
		if !errors.As(tt.err, &p) || p.Code != tt.code {
			t.Errorf("%s: error = %#v, want a Problem with the code %s", tt.name, tt.err, tt.code)
			continue
		}
		if p.Message != tt.want || tt.err.Error() != tt.want {
			t.Errorf("%s: message = %q\n   want %q", tt.name, p.Message, tt.want)
		}
		if p.Key != "" {
			t.Errorf("%s: Key = %q, want none", tt.name, p.Key)
		}
		if tt.cause != nil && !errors.Is(tt.err, tt.cause) {
			t.Errorf("%s: the error does not keep its cause", tt.name)
		}
	}
}

func TestSaveStartsWithACommentAndHoldsOnlyWhatChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Gateway.Port = 9000
	cfg.Gateway.LAN = true
	cfg.Models.Dir = `D:\Pantry`
	cfg.Models.ExtraDirs = []string{`E:\More Models`, "/srv/it's here"}
	cfg.UI.Theme = ThemeCastIron
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := fileHeader + `
[gateway]
port = 9000
lan = true

[models]
dir = 'D:\Pantry'
extra_dirs = ['E:\More Models', "/srv/it's here"]

[ui]
theme = "cast-iron"
`
	if string(data) != want {
		t.Errorf("file =\n%s\nwant\n%s", data, want)
	}
	if !strings.HasPrefix(string(data), "# Spork settings.\n") {
		t.Errorf("the file does not start with a comment that says what it is:\n%s", data)
	}
}

func TestSaveOfTheDefaultsHoldsOnlyTheComment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(path, Default()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if !strings.HasPrefix(line, "#") {
			t.Errorf("the file of the defaults has a line that is not a comment: %q", line)
		}
	}
	// A nil list is the same setting as an empty list.
	cfg := Default()
	cfg.Models.ExtraDirs = nil
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save with a nil list: %v", err)
	}
	again, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Errorf("a nil list changed the file:\n%s", again)
	}
}

func TestSaveThenLoadLosesNothing(t *testing.T) {
	odd := Default()
	odd.Gateway.Host = "fe80::1%eth0"
	odd.Models.Dir = "C:\\Users\\ada\\My Models\\"
	odd.Models.ExtraDirs = []string{
		"",
		`\\pantry\share\models`,
		`it's "quoted" \ both ways`,
		"tab\there, line\nbreak, bell\a, delete\x7f",
		"Modèles/模型/🍴",
		" spaces at both ends ",
		"# not a comment",
		"'",
		`"`,
		`\`,
	}
	odd.UI.Theme = "'''"
	odd.Power.LidPolicy = `"""`

	negative := Default()
	negative.Control.Port = -1
	negative.Gateway.Port = 0
	negative.Logs.MaxFiles = 1 << 40

	tests := []struct {
		name string
		cfg  Config
	}{
		{"the defaults", Default()},
		{"every setting changed", everySettingChanged(t)},
		{"strings that are hard to write", odd},
		{"numbers that are not valid", negative},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := Save(path, tt.cfg); err != nil {
				t.Fatalf("Save: %v", err)
			}
			got, err := Load(path)
			if err != nil {
				data, _ := os.ReadFile(path)
				t.Fatalf("Load: %v\nfile:\n%s", err, data)
			}
			if !reflect.DeepEqual(got, tt.cfg) {
				data, _ := os.ReadFile(path)
				t.Errorf("Load = %+v\nwant   %+v\nfile:\n%s", got, tt.cfg, data)
			}
			// A second trip must give the same bytes.
			first, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := Save(path, got); err != nil {
				t.Fatalf("second Save: %v", err)
			}
			second, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(first) != string(second) {
				t.Errorf("the second save wrote another file:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

func TestEverySettingChangedReallyChangesEverySetting(t *testing.T) {
	def := Default()
	changed := everySettingChanged(t)
	defaults := settings(&def)
	for i, s := range settings(&changed) {
		if s.equal(defaults[i]) {
			t.Errorf("%s still has its default", s.key)
		}
	}
	// So the file of that config must hold every key.
	text := string(encode(changed))
	for _, key := range Keys() {
		_, name, _ := strings.Cut(key, ".")
		if !strings.Contains(text, "\n"+name+" = ") {
			t.Errorf("the file does not hold %s:\n%s", key, text)
		}
	}
}

func TestSaveReplacesTheFileAndLeavesNothingElse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("# written by hand\n[gateway]\nport = 9000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	cfg.Gateway.Port = 9001
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Gateway.Port != 9001 {
		t.Errorf("gateway.port = %d, want 9001", got.Gateway.Port)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.toml" {
		t.Errorf("the folder holds %d entries, want only config.toml", len(entries))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestSaveNeedsTheFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "config.toml")
	err := Save(path, Default())
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileUnwritable {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileUnwritable)
	}
	// The error of the system stays in the chain for a caller that asks.
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want one that is fs.ErrNotExist", err)
	}
	start, end := "Spork cannot write the config file "+path+": ", ". The file is as it was."
	if !strings.HasPrefix(p.Message, start) || !strings.HasSuffix(p.Message, end) || err.Error() != p.Message {
		t.Errorf("message = %q\nwant %q, the words of the system, and %q", p.Message, start, end)
	}
	// The words of the system come without the temporary file and without
	// a second period.
	reason := strings.TrimSuffix(strings.TrimPrefix(p.Message, start), end)
	if reason == "" || strings.ContainsAny(reason, ":.") || strings.Contains(reason, "tmp") {
		t.Errorf("the reason is %q, want only the words of the system", reason)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("the failed save left %d entries behind (error: %v)", len(entries), err)
	}
}

// A string that is not UTF-8 has no TOML form. Save must find that out
// before it touches the file.
func TestSaveKeepsTheOldFileWhenTheSettingsHaveNoTOMLForm(t *testing.T) {
	const old = "[gateway]\nport = 9000\n"
	for name, change := range map[string]func(*Config){
		"a string":                    func(c *Config) { c.Models.Dir = "/srv/\xff\xfe" },
		"a list":                      func(c *Config) { c.Models.ExtraDirs = []string{"/srv/models", "bad \xc3\x28 entry\\"} },
		"a string that needs escapes": func(c *Config) { c.Models.Dir = "\xff'\\" },
	} {
		t.Run(name, func(t *testing.T) {
			path := writeConfig(t, old)
			cfg := Default()
			change(&cfg)
			err := Save(path, cfg)
			var p Problem
			if !errors.As(err, &p) || p.Code != CodeFileUnwritable {
				t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileUnwritable)
			}
			if !strings.Contains(p.Message, path) || !strings.HasSuffix(p.Message, "The file is as it was.") || strings.ContainsAny(p.Message, "\r\n") {
				t.Errorf("message = %q, want one line that names the file and says that it is as it was", p.Message)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != old {
				t.Errorf("the failed save changed the file:\n%s", data)
			}
		})
	}
}

func TestOnDemandEnginesDefaultToBasaltAndAnEmptyListStays(t *testing.T) {
	cfg, err := Load(writeConfig(t, "[gateway]\nport = 9000\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Gateway.OnDemandEngines; !slices.Equal(got, []string{EngineBasalt}) {
		t.Errorf("a file without the key gives %q, want the default [basalt]", got)
	}

	cfg, err = Load(writeConfig(t, "[gateway]\non_demand_engines = []\n"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Gateway.OnDemandEngines; got == nil || len(got) != 0 {
		t.Errorf("on_demand_engines = [] gives %#v, want the empty list", got)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	off := Default()
	off.Gateway.OnDemandEngines = []string{}
	if err := Save(path, off); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "on_demand_engines = []\n") {
		t.Errorf("the file does not hold the empty list:\n%s", data)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := back.Gateway.OnDemandEngines; got == nil || len(got) != 0 {
		t.Errorf("the saved empty list reads back as %#v", got)
	}
}

func TestTOMLString(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", `""`},
		{"system", `"system"`},
		{"127.0.0.1", `"127.0.0.1"`},
		{"/srv/models", `"/srv/models"`},
		{"it's here", `"it's here"`},
		{`D:\Models`, `'D:\Models'`},
		{`\\pantry\share\`, `'\\pantry\share\'`},
		{`say "cheese"`, `'say "cheese"'`},
		{`D:\it's`, `"D:\\it's"`},
		{"a\tb", `"a\tb"`},
		{"a\nb", `"a\nb"`},
		{"a\x00b\x1f\x7f", `"a\u0000b\u001F\u007F"`},
		{"Modèles 模型", `"Modèles 模型"`},
	}
	for _, tt := range tests {
		if got := tomlString(tt.in); got != tt.want {
			t.Errorf("tomlString(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

// The file writer is Spork's own, and the reader is the TOML library. Every
// string that the writer accepts must come back from the reader unchanged.
func FuzzStringsSurviveTheFile(f *testing.F) {
	for _, seed := range []string{
		"", "system", `D:\Models`, `\\pantry\share\`, "it's", `"`, `'"\`, "a\tb\nc\rd", "\x00\x01\x1f\x7f",
		"\u0080\u0085\u009f", "\ufeff", "Modèles 模型 🍴", "#", "[x]", "a = 1", "'''", `"""`, " ", "\\u0041", "\\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			t.Skip("Set refuses a string that is not UTF-8")
		}
		cfg := Default()
		cfg.Gateway.Host = s
		cfg.Models.ExtraDirs = []string{s, "between", s}
		text := encode(cfg)
		got, err := decode(text)
		if err != nil {
			t.Fatalf("the reader refused what the writer wrote for %q: %v\n%s", s, err, text)
		}
		if !reflect.DeepEqual(got, cfg) {
			t.Fatalf("%q came back as %q and %q\n%s", s, got.Gateway.Host, got.Models.ExtraDirs, text)
		}
	})
}

func TestEngineReposRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Engines.Repos.Basalt = EngineRepo{Repo: "https://forge.example/team/basalt", Accepted: "https://forge.example/team/basalt"}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "[engines]") || !strings.Contains(text, `repos.basalt.repo = "https://forge.example/team/basalt"`) {
		t.Errorf("the file does not hold the repository as dotted keys under [engines]:\n%s", text)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(back, cfg) {
		t.Errorf("Load after Save = %+v, want %+v", back.Engines.Repos, cfg.Engines.Repos)
	}

	if got, err := Load(writeConfig(t, "[engines.repos.llamacpp]\nrepo = \"someone/llama.cpp\"\n")); err != nil || got.Engines.Repos.LlamaCpp.Repo != "someone/llama.cpp" {
		t.Errorf("a hand-written repository = %+v, %v; want someone/llama.cpp", got.Engines.Repos, err)
	}
	_, err = Load(writeConfig(t, "[engines.repos.fake]\nrepo = \"a/b\"\n"))
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeInvalidFile {
		t.Errorf("an unknown engine in the file: error = %v, want %s", err, CodeInvalidFile)
	}
}
