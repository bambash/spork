package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// configHome points SPORK_HOME at a folder that does not exist yet, inside a
// temporary folder, and returns the path of that home. Every test of the
// config commands starts with it, so none of them reads or writes the real
// home of the user.
func configHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "spork-home")
	t.Setenv(config.EnvHome, home)
	return home
}

// writeConfigFile creates the home and puts text in its config file.
func writeConfigFile(t *testing.T, home, text string) string {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readConfigFile(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatalf("read the config file: %v", err)
	}
	return string(data)
}

func loadConfigFile(t *testing.T, home string) config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatalf("load the config file: %v", err)
	}
	return cfg
}

func wantNoHome(t *testing.T, home string) {
	t.Helper()
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the command created the home folder (stat error: %v)", err)
	}
}

const defaultSettings = `control.host = 127.0.0.1
control.port = 8765
control.lan = false
gateway.host = 127.0.0.1
gateway.port = 7775
gateway.lan = false
gateway.load_on_demand = true
gateway.on_demand_engines = basalt
network.addresses =
models.dir =
models.extra_dirs =
engines.port_min = 7781
engines.port_max = 7799
engines.dirs =
engines.cublas_dir =
engines.repos.basalt.repo =
engines.repos.basalt.accepted =
engines.repos.llamacpp.repo =
engines.repos.llamacpp.accepted =
engines.repos.vllm.repo =
engines.repos.vllm.accepted =
updates.check = true
power.sleep_guard = true
power.throttle_guard = true
power.lid_policy = warn
ui.theme = system
ui.plain_speech = false
logs.max_size_mb = 10
logs.max_files = 5
history.enabled = true
history.retention_days = 400
chat.keep_history = true
`

func TestConfigPath(t *testing.T) {
	home := configHome(t)
	code, out, errOut := run(t, "config", "path")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
	}
	if want := filepath.Join(home, "config.toml") + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	wantNoHome(t, home)
}

func TestConfigShowWithoutAFilePrintsTheDefaults(t *testing.T) {
	home := configHome(t)
	code, out, errOut := run(t, "config", "show")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
	}
	if out != defaultSettings {
		t.Errorf("output =\n%s\nwant\n%s", out, defaultSettings)
	}
	if errOut != "" {
		t.Errorf("error output = %q, want none", errOut)
	}
	wantNoHome(t, home)
}

func TestConfigShowJSON(t *testing.T) {
	home := configHome(t)
	writeConfigFile(t, home, "[gateway]\nport = 9000\n\n[models]\nextra_dirs = ['/srv/one', '/srv/two']\n")

	code, out, errOut := run(t, "config", "show", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
	}
	var got config.Config
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	want := config.Default()
	want.Gateway.Port = 9000
	want.Models.ExtraDirs = []string{"/srv/one", "/srv/two"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config = %+v\nwant     %+v", got, want)
	}
	// The names in the JSON form are the names in the file.
	for _, name := range []string{`"gateway"`, `"port": 9000`, `"extra_dirs"`, `"retention_days": 400`} {
		if !strings.Contains(out, name) {
			t.Errorf("output does not hold %s:\n%s", name, out)
		}
	}
}

func TestConfigShowJSONWritesAnEmptyListAsAList(t *testing.T) {
	configHome(t)
	code, out, _ := run(t, "config", "show", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, `"extra_dirs": []`) {
		t.Errorf("output does not hold an empty list for extra_dirs:\n%s", out)
	}
}

// A file that was edited by hand can hold values that Spork cannot run with.
// show still prints the settings, and names the problems on the error
// stream.
func TestConfigShowNamesTheProblemsOfTheFile(t *testing.T) {
	home := configHome(t)
	writeConfigFile(t, home, "[gateway]\nport = 70000\n\n[ui]\ntheme = \"neon\"\n")

	for _, args := range [][]string{{"config", "show"}, {"config", "show", "--json"}} {
		code, out, errOut := run(t, args...)
		if code != ExitOK {
			t.Fatalf("%v: exit code = %d, want %d\n%s", args, code, ExitOK, errOut)
		}
		if !strings.Contains(out, "70000") || !strings.Contains(out, "neon") {
			t.Errorf("%v: output does not hold the values of the file:\n%s", args, out)
		}
		if strings.Contains(out, "problem") {
			t.Errorf("%v: the problems are in the output, where a script reads the settings:\n%s", args, out)
		}
		for _, want := range []string{"gateway.port is 70000", "[port_out_of_range]", `ui.theme is "neon"`, "[invalid_choice]"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%v: error output does not hold %q:\n%s", args, want, errOut)
			}
		}
	}
}

func TestConfigGet(t *testing.T) {
	home := configHome(t)
	writeConfigFile(t, home, "[gateway]\nport = 9000\n\n[models]\ndir = '/srv/my models'\n")

	tests := []struct {
		key  string
		want string
	}{
		{"gateway.port", "9000\n"},
		{"control.port", "8765\n"},
		{"gateway.lan", "false\n"},
		{"ui.theme", "system\n"},
		{"models.dir", "/srv/my models\n"},
		{"models.extra_dirs", ""},
	}
	for _, tt := range tests {
		code, out, errOut := run(t, "config", "get", tt.key)
		if code != ExitOK {
			t.Errorf("get %s: exit code = %d, want %d\n%s", tt.key, code, ExitOK, errOut)
			continue
		}
		if out != tt.want {
			t.Errorf("get %s: output = %q, want %q", tt.key, out, tt.want)
		}
	}
}

func TestConfigGetUnknownKey(t *testing.T) {
	configHome(t)
	code, out, errOut := run(t, "config", "get", "gatway.port")
	if code != ExitError {
		t.Fatalf("exit code = %d, want %d", code, ExitError)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	for _, want := range []string{`"gatway.port"`, "Did you mean gateway.port?", "[unknown_key]"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error output does not hold %q:\n%s", want, errOut)
		}
	}
}

func TestConfigSetChangesTheFile(t *testing.T) {
	home := configHome(t)

	code, out, errOut := run(t, "config", "set", "gateway.port", "9000")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
	}
	if out != "gateway.port = 9000\n" {
		t.Errorf("output = %q, want the new setting", out)
	}

	want := config.Default()
	want.Gateway.Port = 9000
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, want) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, want)
	}
	text := readConfigFile(t, home)
	if !strings.HasPrefix(text, "# Spork settings.") {
		t.Errorf("the file does not start with its comment:\n%s", text)
	}
	if !strings.Contains(text, "[gateway]\nport = 9000\n") {
		t.Errorf("the file does not hold the new port:\n%s", text)
	}

	code, out, _ = run(t, "config", "get", "gateway.port")
	if code != ExitOK || out != "9000\n" {
		t.Errorf("get after set: exit code = %d and output = %q, want 0 and the new port", code, out)
	}
}

// TestConfigSetCublasDirEmptiesIt checks the one way back to the default: the
// setting has no unset command, so an empty value clears it.
func TestConfigSetCublasDirEmptiesIt(t *testing.T) {
	home := configHome(t)
	if code, _, errOut := run(t, "config", "set", "engines.cublas_dir", t.TempDir()); code != ExitOK {
		t.Fatalf("set: exit code = %d\n%s", code, errOut)
	}
	if code, _, errOut := run(t, "config", "set", "engines.cublas_dir", ""); code != ExitOK {
		t.Fatalf("empty: exit code = %d\n%s", code, errOut)
	}
	if got := loadConfigFile(t, home).Engines.CublasDir; got != "" {
		t.Errorf("engines.cublas_dir = %q after an empty value, want empty", got)
	}
}

func TestConfigSetKeepsTheOtherSettings(t *testing.T) {
	home := configHome(t)
	steps := [][]string{
		{"gateway.port", "9000"},
		{"ui.theme", "cast-iron"},
		{"gateway.lan", "true"},
		{"gateway.host", "0.0.0.0"},
		{"history.retention_days", "30"},
		{"ui.theme", "linen"},
	}
	for _, step := range steps {
		if code, _, errOut := run(t, "config", "set", step[0], step[1]); code != ExitOK {
			t.Fatalf("set %s %s: exit code = %d\n%s", step[0], step[1], code, errOut)
		}
	}
	want := config.Default()
	want.Gateway.Port = 9000
	want.Gateway.LAN = true
	want.Gateway.Host = "0.0.0.0"
	want.History.RetentionDays = 30
	want.UI.Theme = config.ThemeLinen
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, want) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, want)
	}
}

func TestConfigSetBadValueChangesNothing(t *testing.T) {
	const fileText = "# written by hand\n[history]\nretention_days = 30\n"
	tests := []struct {
		name string
		args []string
		// want are parts of the error output.
		want []string
	}{
		{"not a number", []string{"gateway.port", "abc"}, []string{"gateway.port", "whole number", "[invalid_value]"}},
		{"a port out of range", []string{"gateway.port", "70000"}, []string{"not changed", "gateway.port is 70000", "[port_out_of_range]"}},
		{"not a switch", []string{"gateway.lan", "maybe"}, []string{"true or false", "[invalid_value]"}},
		{"a key that does not exist", []string{"gatway.port", "9001"}, []string{"Did you mean gateway.port?", "[unknown_key]"}},
		{"a host without the LAN switch", []string{"gateway.host", "0.0.0.0"}, []string{"not changed", "gateway.lan", "[lan_required_for_host]"}},
		{"a host that is not an address", []string{"gateway.host", "localhost"}, []string{"[invalid_host]"}},
		{"a loopback address that the gateway does not hold", []string{"gateway.host", "127.0.0.2"}, []string{"not changed", "gateway.host is 127.0.0.2", "Use 127.0.0.1 to serve this machine only.", "[invalid_host]"}},
		{"a gateway host with a zone", []string{"gateway.host", "fe80::1%eth0"}, []string{"not changed", "has a zone", "[invalid_host]"}},
		{"a control host without its switch", []string{"control.host", "0.0.0.0"}, []string{"not changed", "control.lan", "[lan_required_for_host]"}},
		{"a control host of the network", []string{"control.host", "192.168.7.20"}, []string{"[invalid_host]"}},
		{"a choice that does not exist", []string{"ui.theme", "dark"}, []string{"system, linen, cast-iron", "[invalid_choice]"}},
		{"the port of the other listener", []string{"control.port", "7775"}, []string{"both 7775", "[ports_equal]"}},
		{"a port inside the engine range", []string{"control.port", "7785"}, []string{"[port_range_invalid]"}},
		{"a relative folder", []string{"models.dir", "models"}, []string{"full path", "[path_not_absolute]"}},
		{"a relative folder in a list", []string{"models.extra_dirs", t.TempDir(), "models"}, []string{"Entry 2", "[path_not_absolute]"}},
		{"a number below the least", []string{"logs.max_files", "0"}, []string{"[out_of_range]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name+" with a file", func(t *testing.T) {
			home := configHome(t)
			writeConfigFile(t, home, fileText)

			code, out, errOut := run(t, append([]string{"config", "set"}, tt.args...)...)
			if code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
			if out != "" {
				t.Errorf("output = %q, want none", out)
			}
			for _, want := range tt.want {
				if !strings.Contains(errOut, want) {
					t.Errorf("error output does not hold %q:\n%s", want, errOut)
				}
			}
			if got := readConfigFile(t, home); got != fileText {
				t.Errorf("the file changed:\n%s", got)
			}
			entries, err := os.ReadDir(home)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("the home holds %d entries, want only the config file", len(entries))
			}
		})
		t.Run(tt.name+" without a file", func(t *testing.T) {
			home := configHome(t)
			code, _, _ := run(t, append([]string{"config", "set"}, tt.args...)...)
			if code != ExitError {
				t.Errorf("exit code = %d, want %d", code, ExitError)
			}
			wantNoHome(t, home)
		})
	}
}

func TestConfigSetList(t *testing.T) {
	home := configHome(t)
	one, two := filepath.Join(t.TempDir(), "one"), filepath.Join(t.TempDir(), "two with a space")

	code, out, errOut := run(t, "config", "set", "models.extra_dirs", one, two)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
	}
	if want := "models.extra_dirs = " + one + "\nmodels.extra_dirs = " + two + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if got := loadConfigFile(t, home).Models.ExtraDirs; !reflect.DeepEqual(got, []string{one, two}) {
		t.Errorf("extra_dirs in the file = %q, want %q", got, []string{one, two})
	}

	code, out, _ = run(t, "config", "get", "models.extra_dirs")
	if code != ExitOK || out != one+"\n"+two+"\n" {
		t.Errorf("get: exit code = %d and output = %q, want one entry on each line", code, out)
	}
	code, out, _ = run(t, "config", "show")
	if code != ExitOK || !strings.Contains(out, "models.extra_dirs = "+one+"\nmodels.extra_dirs = "+two+"\n") {
		t.Errorf("show: exit code = %d, and the output does not hold one line for each entry:\n%s", code, out)
	}

	// One value replaces the list.
	if code, _, errOut := run(t, "config", "set", "models.extra_dirs", two); code != ExitOK {
		t.Fatalf("set one value: exit code = %d\n%s", code, errOut)
	}
	if got := loadConfigFile(t, home).Models.ExtraDirs; !reflect.DeepEqual(got, []string{two}) {
		t.Errorf("extra_dirs in the file = %q, want only %q", got, two)
	}

	// An empty value clears it.
	code, out, errOut = run(t, "config", "set", "models.extra_dirs", "")
	if code != ExitOK {
		t.Fatalf("clear: exit code = %d\n%s", code, errOut)
	}
	if out != "models.extra_dirs =\n" {
		t.Errorf("clear: output = %q, want the empty setting", out)
	}
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, config.Default()) {
		t.Errorf("config in the file = %+v, want the defaults", got)
	}
	if code, out, _ := run(t, "config", "get", "models.extra_dirs"); code != ExitOK || out != "" {
		t.Errorf("get of the empty list: exit code = %d and output = %q, want no line", code, out)
	}
}

// The usual way to get two values is a path with a space and no quotes. The
// second half must not be dropped without a word.
func TestConfigSetRefusesTwoValuesForOneValue(t *testing.T) {
	home := configHome(t)
	code, out, errOut := run(t, "config", "set", "models.dir", filepath.Join(t.TempDir(), "My"), "Models")
	if code != ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, ExitUsage)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	for _, want := range []string{"models.dir takes one value", "quotes"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error output does not hold %q:\n%s", want, errOut)
		}
	}
	wantNoHome(t, home)
}

func TestConfigSetOfTheValueInPlaceWritesNothing(t *testing.T) {
	t.Run("a default without a file", func(t *testing.T) {
		home := configHome(t)
		code, out, errOut := run(t, "config", "set", "gateway.port", "7775")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
		}
		if out != "gateway.port = 7775\n" {
			t.Errorf("output = %q, want the setting", out)
		}
		wantNoHome(t, home)
	})
	t.Run("the value of a file that was written by hand", func(t *testing.T) {
		const fileText = "# my notes\ngateway.port = 9000 # the door\n"
		home := configHome(t)
		writeConfigFile(t, home, fileText)
		code, _, errOut := run(t, "config", "set", "gateway.port", "9000")
		if code != ExitOK {
			t.Fatalf("exit code = %d, want %d\n%s", code, ExitOK, errOut)
		}
		if got := readConfigFile(t, home); got != fileText {
			t.Errorf("the file changed:\n%s", got)
		}
	})
}

// A set never writes settings that Spork cannot run with, also when the
// problem was in the file before. The user repairs the setting that is
// wrong first.
// The lines of the problems that the tests below put in a config file.
const (
	badPortLine  = "gateway.port is 70000. A port is a number from 1 to 65535. [port_out_of_range]"
	badThemeLine = `ui.theme is "teal". Use one of: system, linen, cast-iron. [invalid_choice]`
)

func TestConfigSetWithAProblemInTheFile(t *testing.T) {
	const fileText = "[gateway]\nport = 70000\n"
	home := configHome(t)
	path := writeConfigFile(t, home, fileText)

	// The new value is good. The command says that the problem was there
	// before, and how to correct it.
	code, out, errOut := run(t, "config", "set", "ui.theme", "linen")
	if code != ExitError {
		t.Fatalf("exit code = %d, want %d", code, ExitError)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	want := "spork: the config file was not changed, because it already has a problem:\n" +
		"  " + badPortLine + "\n" +
		"Correct gateway.port first: run 'spork config set gateway.port <value>', or edit " + path + ".\n"
	if errOut != want {
		t.Errorf("error output:\n%s\nwant:\n%s", errOut, want)
	}
	if got := readConfigFile(t, home); got != fileText {
		t.Errorf("the file changed:\n%s", got)
	}

	// The value that is in place changes nothing either.
	if code, _, errOut := run(t, "config", "set", "ui.theme", "system"); code != ExitError || errOut != want {
		t.Errorf("set of the value in place: exit code = %d, error output:\n%s\nwant:\n%s", code, errOut, want)
	}

	// The command does what its message says.
	if code, _, errOut := run(t, "config", "set", "gateway.port", "9000"); code != ExitOK || errOut != "" {
		t.Fatalf("repair: exit code = %d, error output:\n%s", code, errOut)
	}
	if code, _, errOut := run(t, "config", "set", "ui.theme", "linen"); code != ExitOK || errOut != "" {
		t.Fatalf("set after the repair: exit code = %d, error output:\n%s", code, errOut)
	}
	wantCfg := config.Default()
	wantCfg.Gateway.Port = 9000
	wantCfg.UI.Theme = config.ThemeLinen
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, wantCfg) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, wantCfg)
	}
}

// A bad value for one setting and an older problem in another setting are
// two things to put right. The message keeps them apart.
func TestConfigSetNamesItsOwnProblemBeforeTheProblemOfTheFile(t *testing.T) {
	const fileText = "[gateway]\nport = 70000\n"
	home := configHome(t)
	path := writeConfigFile(t, home, fileText)

	code, out, errOut := run(t, "config", "set", "ui.theme", "teal")
	if code != ExitError {
		t.Fatalf("exit code = %d, want %d", code, ExitError)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	want := "spork: the config file was not changed, because the settings would have a problem:\n" +
		"  " + badThemeLine + "\n" +
		"The file also has a problem already:\n" +
		"  " + badPortLine + "\n" +
		"Correct gateway.port first: run 'spork config set gateway.port <value>', or edit " + path + ".\n"
	if errOut != want {
		t.Errorf("error output:\n%s\nwant:\n%s", errOut, want)
	}
	if got := readConfigFile(t, home); got != fileText {
		t.Errorf("the file changed:\n%s", got)
	}

	// A bad value for the setting that is wrong in the file is a problem of
	// the new value, not of the file.
	code, _, errOut = run(t, "config", "set", "gateway.port", "70000")
	want = "spork: the config file was not changed, because the settings would have a problem:\n" +
		"  " + badPortLine + "\n"
	if code != ExitError || errOut != want {
		t.Errorf("exit code = %d, error output:\n%s\nwant:\n%s", code, errOut, want)
	}
	if got := readConfigFile(t, home); got != fileText {
		t.Errorf("the file changed:\n%s", got)
	}
}

// The message tells the user to correct each wrong setting with "set". That
// works only when the set of one wrong setting does not fail on the other.
func TestConfigSetRepairsAFileWithTwoProblems(t *testing.T) {
	const fileText = "[gateway]\nport = 70000\n\n[ui]\ntheme = \"teal\"\n"
	home := configHome(t)
	path := writeConfigFile(t, home, fileText)

	// A setting that has no problem does not change.
	code, out, errOut := run(t, "config", "set", "updates.check", "false")
	if code != ExitError || out != "" {
		t.Fatalf("exit code = %d and output = %q, want %d and no output", code, out, ExitError)
	}
	want := "spork: the config file was not changed, because it already has 2 problems:\n" +
		"  " + badPortLine + "\n" +
		"  " + badThemeLine + "\n" +
		"Correct gateway.port and ui.theme first: run 'spork config set <key> <value>' for each, or edit " + path + ".\n"
	if errOut != want {
		t.Errorf("error output:\n%s\nwant:\n%s", errOut, want)
	}

	// A repair with another bad value changes nothing.
	code, _, errOut = run(t, "config", "set", "ui.theme", "plum")
	want = "spork: the config file was not changed, because the settings would have a problem:\n" +
		"  ui.theme is \"plum\". Use one of: system, linen, cast-iron. [invalid_choice]\n" +
		"The file also has a problem already:\n" +
		"  " + badPortLine + "\n" +
		"Correct gateway.port first: run 'spork config set gateway.port <value>', or edit " + path + ".\n"
	if code != ExitError || errOut != want {
		t.Errorf("exit code = %d, error output:\n%s\nwant:\n%s", code, errOut, want)
	}
	if got := readConfigFile(t, home); got != fileText {
		t.Fatalf("the file changed:\n%s", got)
	}

	// The first repair is written, and the command names what is left.
	code, out, errOut = run(t, "config", "set", "ui.theme", "linen")
	if code != ExitOK {
		t.Fatalf("first repair: exit code = %d\n%s", code, errOut)
	}
	if out != "ui.theme = linen\n" {
		t.Errorf("first repair: output = %q", out)
	}
	if want := "spork: problem: " + badPortLine + "\n"; errOut != want {
		t.Errorf("first repair: error output:\n%s\nwant:\n%s", errOut, want)
	}
	wantCfg := config.Default()
	wantCfg.Gateway.Port = 70000
	wantCfg.UI.Theme = config.ThemeLinen
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, wantCfg) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, wantCfg)
	}

	// The second repair leaves a file without a problem.
	code, out, errOut = run(t, "config", "set", "gateway.port", "9000")
	if code != ExitOK || out != "gateway.port = 9000\n" || errOut != "" {
		t.Fatalf("second repair: exit code = %d, output = %q, error output:\n%s", code, out, errOut)
	}
	wantCfg.Gateway.Port = 9000
	got := loadConfigFile(t, home)
	if !reflect.DeepEqual(got, wantCfg) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, wantCfg)
	}
	if problems := got.Validate(); len(problems) != 0 {
		t.Errorf("the file still has problems: %+v", problems)
	}
}

// A problem of two settings ends with a change to either one. The set of
// the one that the problem does not name as its key is a repair too.
func TestConfigSetRepairsAProblemOfTwoSettings(t *testing.T) {
	home := configHome(t)
	writeConfigFile(t, home, "[control]\nport = 7775\n\n[ui]\ntheme = \"teal\"\n")

	code, out, errOut := run(t, "config", "set", "control.port", "7780")
	if code != ExitOK {
		t.Fatalf("exit code = %d\n%s", code, errOut)
	}
	if out != "control.port = 7780\n" {
		t.Errorf("output = %q", out)
	}
	if want := "spork: problem: " + badThemeLine + "\n"; errOut != want {
		t.Errorf("error output:\n%s\nwant:\n%s", errOut, want)
	}
	wantCfg := config.Default()
	wantCfg.Control.Port = 7780
	wantCfg.UI.Theme = "teal"
	if got := loadConfigFile(t, home); !reflect.DeepEqual(got, wantCfg) {
		t.Errorf("config in the file = %+v\nwant              %+v", got, wantCfg)
	}
}

// A file that holds a loopback host the gateway does not hold: another setting
// is refused until the host is set to 127.0.0.1, and that set repairs the file.
func TestConfigSetRepairsAnUnheldLoopbackHost(t *testing.T) {
	home := configHome(t)
	const text = "[gateway]\nhost = \"127.0.0.2\"\n"
	writeConfigFile(t, home, text)

	code, _, errOut := run(t, "config", "set", "gateway.port", "7790")
	if code == ExitOK || !strings.Contains(errOut, "not changed") || !strings.Contains(errOut, "[invalid_host]") {
		t.Errorf("set of another setting: exit %d, stderr %q; want a refusal that names the stale host", code, errOut)
	}
	if got := loadConfigFile(t, home); got.Gateway.Host != "127.0.0.2" {
		t.Errorf("refused set changed the host to %q", got.Gateway.Host)
	}

	code, _, errOut = run(t, "config", "set", "gateway.host", "127.0.0.1")
	if code != ExitOK {
		t.Fatalf("repair: exit code = %d\n%s", code, errOut)
	}
	if got := loadConfigFile(t, home); got.Gateway.Host != "127.0.0.1" {
		t.Errorf("repaired host = %q, want 127.0.0.1", got.Gateway.Host)
	}
	if problems := loadConfigFile(t, home).Validate(); len(problems) != 0 {
		t.Errorf("the repaired file still has problems: %+v", problems)
	}
}

func TestNotChangedNamesEveryKeyOnce(t *testing.T) {
	path := filepath.Join("home", "config.toml")
	stale := []config.Problem{
		{Code: "code_a", Key: "gateway.port", Message: "First."},
		{Code: "code_b", Key: "gateway.port", Message: "Second."},
		{Code: "code_c", Key: "ui.theme", Message: "Third."},
		{Code: "code_d", Key: "logs.max_files", Message: "Fourth."},
	}
	tests := []struct {
		name         string
		fresh, stale []config.Problem
		want         string
	}{
		{
			name:  "two problems of one setting",
			stale: stale[:2],
			want: "the config file was not changed, because it already has 2 problems:\n" +
				"  First. [code_a]\n  Second. [code_b]\n" +
				"Correct gateway.port first: run 'spork config set gateway.port <value>', or edit " + path + ".",
		},
		{
			name:  "three settings",
			stale: stale,
			want: "the config file was not changed, because it already has 4 problems:\n" +
				"  First. [code_a]\n  Second. [code_b]\n  Third. [code_c]\n  Fourth. [code_d]\n" +
				"Correct gateway.port, ui.theme and logs.max_files first: run 'spork config set <key> <value>' for each, or edit " + path + ".",
		},
		{
			name:  "two fresh problems and two stale ones",
			fresh: stale[2:],
			stale: stale[:2],
			want: "the config file was not changed, because the settings would have 2 problems:\n" +
				"  Third. [code_c]\n  Fourth. [code_d]\n" +
				"The file also has 2 problems already:\n" +
				"  First. [code_a]\n  Second. [code_b]\n" +
				"Correct gateway.port first: run 'spork config set gateway.port <value>', or edit " + path + ".",
		},
		{
			name:  "fresh problems only",
			fresh: stale[:1],
			want:  "the config file was not changed, because the settings would have a problem:\n  First. [code_a]",
		},
	}
	for _, tt := range tests {
		if got := notChanged(path, tt.fresh, tt.stale).Error(); got != tt.want {
			t.Errorf("%s:\n%s\nwant:\n%s", tt.name, got, tt.want)
		}
	}
}

func TestConfigCommandsRefuseABrokenFile(t *testing.T) {
	const fileText = "[gateway]\nhost = \"127.0.0.1\"\nprot = 9000\n"
	for _, args := range [][]string{
		{"config", "show"},
		{"config", "show", "--json"},
		{"config", "get", "gateway.port"},
		{"config", "set", "gateway.port", "9001"},
	} {
		home := configHome(t)
		path := writeConfigFile(t, home, fileText)

		code, out, errOut := run(t, args...)
		if code != ExitError {
			t.Errorf("%v: exit code = %d, want %d", args, code, ExitError)
		}
		if out != "" {
			t.Errorf("%v: output = %q, want none", args, out)
		}
		for _, want := range []string{path, `"gateway.prot"`, "line 3", "gateway.port", "[invalid_file]"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%v: error output does not hold %q:\n%s", args, want, errOut)
			}
		}
		if got := readConfigFile(t, home); got != fileText {
			t.Errorf("%v: the file changed:\n%s", args, got)
		}
	}
}

// Every failure to read or to write the files ends with a stable code, as
// every other failure does.
func TestConfigCommandsReportAFileTheyCannotRead(t *testing.T) {
	for _, args := range [][]string{
		{"config", "show"},
		{"config", "show", "--json"},
		{"config", "get", "gateway.port"},
		{"config", "set", "gateway.port", "9001"},
	} {
		home := configHome(t)
		// A folder where the file belongs cannot be read as a file, on
		// every system and for every user.
		path := filepath.Join(home, "config.toml")
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}

		code, out, errOut := run(t, args...)
		if code != ExitError {
			t.Errorf("%v: exit code = %d, want %d", args, code, ExitError)
		}
		if out != "" {
			t.Errorf("%v: output = %q, want none", args, out)
		}
		for _, want := range []string{
			"Spork cannot read the config file " + path + ": it is a folder, not a file.",
			"[file_unreadable]",
		} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%v: error output does not hold %q:\n%s", args, want, errOut)
			}
		}
		entries, err := os.ReadDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Errorf("%v: the home holds %d entries, want only what the test made", args, len(entries))
		}
	}
}

func TestConfigSetReportsAFolderItCannotCreate(t *testing.T) {
	home := configHome(t)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// A file is where the first folder of the home belongs.
	inTheWay := filepath.Join(home, "run")
	if err := os.WriteFile(inTheWay, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, "config", "set", "gateway.port", "9000")
	if code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	for _, want := range []string{
		"Spork cannot create the folder " + inTheWay + ": a file has that name.",
		"[home_unwritable]",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error output does not hold %q:\n%s", want, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); !os.IsNotExist(err) {
		t.Errorf("the command wrote a config file (stat error: %v)", err)
	}
}

func TestConfigSetReportsAFileItCannotWrite(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to replace a read-only file; internal/config tests a failed write on every system")
	}
	const fileText = "[gateway]\nport = 9000\n"
	home := configHome(t)
	path := writeConfigFile(t, home, fileText)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	// The cleanup of the temporary folder needs a file that it can remove.
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	code, out, errOut := run(t, "config", "set", "gateway.port", "9001")
	if code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if out != "" {
		t.Errorf("output = %q, want none", out)
	}
	for _, want := range []string{
		"Spork cannot write the config file " + path,
		"The file is as it was.",
		"Check that the file is not read-only",
		"[file_unwritable]",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("error output does not hold %q:\n%s", want, errOut)
		}
	}
	if got := readConfigFile(t, home); got != fileText {
		t.Errorf("the file changed:\n%s", got)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("the failed write left %s behind", entry.Name())
		}
	}
}

func TestConfigUsageErrors(t *testing.T) {
	tests := [][]string{
		{"config", "nope"},
		{"config", "path", "extra"},
		{"config", "show", "extra"},
		{"config", "show", "--nope"},
		{"config", "get"},
		{"config", "get", "gateway.port", "extra"},
		{"config", "set"},
		{"config", "set", "gateway.port"},
	}
	for _, args := range tests {
		home := configHome(t)
		code, out, errOut := run(t, args...)
		if code != ExitUsage {
			t.Errorf("%v: exit code = %d, want %d\n%s", args, code, ExitUsage, errOut)
		}
		if out != "" {
			t.Errorf("%v: output = %q, want none", args, out)
		}
		if !strings.Contains(errOut, "spork --help") {
			t.Errorf("%v: error output does not point at the help:\n%s", args, errOut)
		}
		wantNoHome(t, home)
	}
}

func TestConfigUsageErrorNamesTheArguments(t *testing.T) {
	configHome(t)
	_, _, errOut := run(t, "config", "set", "gateway.port")
	if !strings.Contains(errOut, "spork config set <key> <value>") {
		t.Errorf("error output does not show the arguments:\n%s", errOut)
	}
	_, _, errOut = run(t, "config", "nope")
	if !strings.Contains(errOut, `unknown command "nope" for "spork config"`) {
		t.Errorf("error output does not name the unknown command:\n%s", errOut)
	}
}

func TestConfigWithoutACommandPrintsTheHelp(t *testing.T) {
	home := configHome(t)
	code, out, _ := run(t, "config")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	for _, name := range []string{"path", "show", "get", "set"} {
		if !strings.Contains(out, "\n  "+name+" ") {
			t.Errorf("the help does not list %q:\n%s", name, out)
		}
	}
	wantNoHome(t, home)
}

func TestConfigHelpSaysWhichSettingsSporkDoesNotRead(t *testing.T) {
	configHome(t)
	_, out, _ := run(t, "config", "--help")
	if !strings.Contains(out, "Spork does not read the power.* and ui.* settings yet.") {
		t.Errorf("the help of config does not name the settings that Spork does not read:\n%s", out)
	}
	_, out, _ = run(t, "config", "set", "--help")
	if strings.Contains(out, "ui.theme") {
		t.Errorf("the help of config set still uses ui.theme:\n%s", out)
	}
	if !strings.Contains(out, "spork config set history.retention_days 90") {
		t.Errorf("the help of config set has no history.retention_days example:\n%s", out)
	}
}

func TestConfigIsInTheHelpOfSpork(t *testing.T) {
	configHome(t)
	code, out, _ := run(t)
	if code != ExitOK || !strings.Contains(out, "\n  config ") {
		t.Errorf("exit code = %d, and the help does not list config:\n%s", code, out)
	}
}

func TestConfigNeedsAHomeThatIsAFullPath(t *testing.T) {
	t.Setenv(config.EnvHome, "relative-spork-home")
	// Run in an empty folder, so a home made by mistake would be seen.
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{"config", "path"},
		{"config", "show"},
		{"config", "get", "gateway.port"},
		{"config", "set", "gateway.port", "9000"},
	} {
		code, out, errOut := run(t, args...)
		if code != ExitError {
			t.Errorf("%v: exit code = %d, want %d", args, code, ExitError)
		}
		if out != "" {
			t.Errorf("%v: output = %q, want none", args, out)
		}
		for _, want := range []string{"SPORK_HOME", "relative-spork-home", "[home_not_resolved]"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("%v: error output does not hold %q:\n%s", args, want, errOut)
			}
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the commands made %d entries in the working directory", len(entries))
	}
}

// TestConfigSetWaitsForTheLock: a set waits while another writer holds the
// lock of the config file, and it writes once the lock is released.
func TestConfigSetWaitsForTheLock(t *testing.T) {
	home := configHome(t)
	path := writeConfigFile(t, home, "")
	unlock, err := winsys.LockTransientFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		code   int
		errOut string
	}
	done := make(chan result, 1)
	go func() {
		code, _, errOut := run(t, "config", "set", "updates.check", "false")
		done <- result{code, errOut}
	}()
	select {
	case r := <-done:
		_ = unlock()
		t.Fatalf("the set returned while another writer held the lock: exit code %d\n%s", r.code, r.errOut)
	case <-time.After(50 * time.Millisecond):
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.code != ExitOK {
			t.Fatalf("exit code = %d, want %d\n%s", r.code, ExitOK, r.errOut)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the set did not return after the lock was released")
	}
	if got := loadConfigFile(t, home); got.Updates.Check {
		t.Error("the file holds updates.check true, want false")
	}
}

// TestConfigSetAndAnotherWriterKeepBothChanges runs "spork config set" and a
// config.Update of another key at the same time, for many rounds. Neither
// writer loses the change of the other.
func TestConfigSetAndAnotherWriterKeepBothChanges(t *testing.T) {
	home := configHome(t)
	writeConfigFile(t, home, "")
	const rounds = 20
	retention := []string{"120", "90"}
	errs := make(chan string, 2*rounds)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range rounds {
			code, _, errOut := run(t, "config", "set", "history.retention_days", retention[i%2])
			if code != ExitOK {
				errs <- "config set: " + errOut
			}
		}
	}()
	go func() {
		defer wg.Done()
		path := filepath.Join(home, "config.toml")
		for i := range rounds {
			check := i%2 == 0
			_, err := config.Update(context.Background(), path, func(c *config.Config) error {
				if c.Updates.Check == check {
					return config.ErrNoChange
				}
				c.Updates.Check = check
				return nil
			})
			if err != nil {
				errs <- "config.Update: " + err.Error()
			}
		}
	}()
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	got := loadConfigFile(t, home)
	if got.History.RetentionDays != 90 {
		t.Errorf("history.retention_days = %d, want 90: the set of the last round", got.History.RetentionDays)
	}
	if got.Updates.Check {
		t.Error("updates.check is true, want false: the last change of the other writer")
	}
}

// network.addresses takes two values in one command and saves both. A public
// address and a host name are refused, and the file does not change.
func TestConfigSetNetworkAddresses(t *testing.T) {
	home := configHome(t)
	code, _, errOut := run(t, "config", "set", "network.addresses", "192.168.1.20", "10.0.0.5")
	if code != ExitOK {
		t.Fatalf("set two addresses: exit code = %d\n%s", code, errOut)
	}
	if got := loadConfigFile(t, home).Network.Addresses; !reflect.DeepEqual(got, []string{"192.168.1.20", "10.0.0.5"}) {
		t.Errorf("addresses in the file = %q, want both", got)
	}

	// An empty value empties the list.
	if code, _, errOut := run(t, "config", "set", "network.addresses", ""); code != ExitOK {
		t.Fatalf("clear: exit code = %d\n%s", code, errOut)
	}
	if got := loadConfigFile(t, home).Network.Addresses; len(got) != 0 {
		t.Errorf("addresses after the clear = %q, want none", got)
	}
	if code, _, errOut := run(t, "config", "set", "network.addresses", "192.168.1.20", "10.0.0.5"); code != ExitOK {
		t.Fatalf("set again: exit code = %d\n%s", code, errOut)
	}
	before := readConfigFile(t, home)

	for _, bad := range []string{"8.8.8.8", "pc.example"} {
		if code, _, _ := run(t, "config", "set", "network.addresses", "192.168.1.20", bad); code == ExitOK {
			t.Errorf("set %s: exit code = %d, want a failure", bad, code)
		}
		if after := readConfigFile(t, home); after != before {
			t.Errorf("set %s changed the file:\n%s", bad, after)
		}
	}
}

// TestSetupErrorOfTheConfigFileHoldsNoPath checks that a command other than
// the config commands names the config file without its path, and points to
// spork config path. A broken file and a folder in its place both count.
func TestSetupErrorOfTheConfigFileHoldsNoPath(t *testing.T) {
	const fileText = "[gateway]\nhost = \"127.0.0.1\"\nprot = 9000\n"
	t.Run("a broken file", func(t *testing.T) {
		home := configHome(t)
		writeConfigFile(t, home, fileText)
		checkConfigSetupError(t, home, "[invalid_file]")
	})
	t.Run("a folder in place of the file", func(t *testing.T) {
		home := configHome(t)
		if err := os.MkdirAll(filepath.Join(home, "config.toml"), 0o700); err != nil {
			t.Fatal(err)
		}
		checkConfigSetupError(t, home, "[file_unreadable]")
	})
}

func checkConfigSetupError(t *testing.T, home, code string) {
	t.Helper()
	_, _, err := loadConfig()
	if err == nil {
		t.Fatal("loadConfig read the broken config file")
	}
	text := err.Error()
	if strings.Contains(text, home) {
		t.Errorf("error holds the home: %q", text)
	}
	for _, want := range []string{"spork config path", code} {
		if !strings.Contains(text, want) {
			t.Errorf("error = %q, want it to hold %q", text, want)
		}
	}
	code2, out, errOut := run(t, "keys", "list")
	if code2 == 0 || out != "" {
		t.Errorf("keys list: exit %d, output %q; want a failure with no output", code2, out)
	}
	if strings.Contains(errOut, home) {
		t.Errorf("keys list holds the home: %q", errOut)
	}
	if !strings.Contains(errOut, "spork config path") {
		t.Errorf("keys list = %q, want it to point to spork config path", errOut)
	}
}
