package engine

import (
	"slices"
	"strings"
	"testing"
)

// hostileBase is an environment like the one of a developer's shell: the
// system variables, and many variables that an engine must never see.
func hostileBase() []string {
	return []string{
		"Path=/usr/local/bin:/usr/bin",
		"SystemRoot=/windows",
		"TEMP=/tmp/user",
		"USERPROFILE=/home/cook",
		"HOME=/home/cook",
		"LANG=en_US.UTF-8",
		"HF_TOKEN=base-token-that-must-not-leak",
		"OPENAI_API_KEY=base-key-that-must-not-leak",
		"HTTPS_PROXY=http://user:base-password@proxy.invalid:3128",
		"SPORK_ADMIN_TOKEN=base-admin-that-must-not-leak",
		"LLAMA_ARG_PORT=9",
		"LLAMA_API_KEY=base-engine-key-that-must-not-leak",
		"PYTHONPATH=/somewhere/else",
		"LD_PRELOAD=/somewhere/else.so",
		"CUDA_INJECTION64_PATH=/somewhere/else.dll",
		"CUDA_VISIBLE_DEVICES=0",
		`=::=::\`, // Windows keeps hidden entries that start with "=".
		"NOEQUALS",
		"",
	}
}

func envMap(t *testing.T, env []string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(env))
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			t.Fatalf("entry %q is not NAME=value", entry)
		}
		if _, dup := out[name]; dup {
			t.Fatalf("the name %q is set twice", name)
		}
		out[name] = value
	}
	return out
}

func TestBuildEnvKeepsOnlyTheAllowList(t *testing.T) {
	env, err := BuildEnv(hostileBase(), EnvSpec{})
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(t, env)
	want := map[string]string{
		"Path":        "/usr/local/bin:/usr/bin",
		"SystemRoot":  "/windows",
		"TEMP":        "/tmp/user",
		"USERPROFILE": "/home/cook",
		"HOME":        "/home/cook",
		"LANG":        "en_US.UTF-8",
	}
	if len(got) != len(want) {
		t.Errorf("the environment has %d entries, want %d: %q", len(got), len(want), env)
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
	if joined := strings.Join(env, "\n"); strings.Contains(joined, "must-not-leak") || strings.Contains(joined, "base-password") {
		t.Errorf("a credential of the base environment reached the engine: %q", env)
	}
}

func TestBuildEnvIsSortedAndStable(t *testing.T) {
	spec := EnvSpec{
		Inherit: []string{"CUDA_VISIBLE_DEVICES"},
		Extra:   map[string]string{"ZED": "1", "alpha": "2", "Mid": "3"},
		Set:     map[string]string{"STUB_KEY": testKey},
	}
	first, err := BuildEnv(hostileBase(), spec)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(first))
	for i, entry := range first {
		name, _, _ := strings.Cut(entry, "=")
		names[i] = strings.ToUpper(name)
	}
	if !slices.IsSorted(names) {
		t.Errorf("the entries are not in name order: %q", names)
	}
	shuffled := hostileBase()
	slices.Reverse(shuffled)
	for range 20 {
		again, err := BuildEnv(shuffled, spec)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(again, first) {
			t.Fatalf("the same input gave two environments:\n%q\n%q", first, again)
		}
	}
}

func TestBuildEnvInheritExtraAndSet(t *testing.T) {
	env, err := BuildEnv(hostileBase(), EnvSpec{
		Inherit: []string{"cuda_visible_devices", "NOT_IN_BASE"},
		Extra:   map[string]string{"STUB_LOG": "quiet", "Cuda_Visible_Devices": "1"},
		Set:     map[string]string{"STUB_KEY": testKey, "home": "/instance"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(t, env)
	// The recipe may override an inherited variable of the adapter. There is
	// one entry for a name, whatever its case.
	if got["Cuda_Visible_Devices"] != "1" {
		t.Errorf("the recipe did not override the inherited variable: %q", env)
	}
	if _, twice := got["CUDA_VISIBLE_DEVICES"]; twice {
		t.Errorf("one variable is set under two spellings: %q", env)
	}
	if got["STUB_LOG"] != "quiet" {
		t.Errorf("the variable of the recipe is missing: %q", env)
	}
	if got["STUB_KEY"] != testKey {
		t.Error("the variable of the adapter is missing")
	}
	// The adapter wins over the base environment, whatever the case.
	if got["home"] != "/instance" {
		t.Errorf("the adapter did not win over the base environment: %q", env)
	}
	if _, twice := got["HOME"]; twice {
		t.Errorf("one variable is set under two spellings: %q", env)
	}
	if _, ok := got["NOT_IN_BASE"]; ok {
		t.Error("a variable that the base does not have appeared from nowhere")
	}
}

func TestBuildEnvRefusals(t *testing.T) {
	spec := func(extra map[string]string) EnvSpec {
		return EnvSpec{
			Extra:  extra,
			Refuse: []string{"LLAMA_ARG_*", "STUB_CONFIG"},
			Set:    map[string]string{"STUB_KEY": testKey},
		}
	}
	tests := []struct {
		name  string
		extra map[string]string
		want  Code
	}{
		{"system variable", map[string]string{"PATH": "/evil"}, CodeEnvRefused},
		{"system variable in another case", map[string]string{"SystemRoot": "/evil"}, CodeEnvRefused},
		{"profile folder", map[string]string{"userprofile": "/evil"}, CodeEnvRefused},
		{"variable of the adapter", map[string]string{"STUB_KEY": "another-key"}, CodeEnvRefused},
		{"variable of the adapter in another case", map[string]string{"stub_key": "another-key"}, CodeEnvRefused},
		{"refused by a pattern", map[string]string{"LLAMA_ARG_PORT": "9"}, CodeEnvRefused},
		{"refused by a pattern in another case", map[string]string{"llama_arg_host": "0.0.0.0"}, CodeEnvRefused},
		{"refused by name", map[string]string{"STUB_CONFIG": "x.yaml"}, CodeEnvRefused},
		{"loader variable", map[string]string{"LD_PRELOAD": "/evil.so"}, CodeEnvRefused},
		{"loader variable of another system", map[string]string{"DYLD_INSERT_LIBRARIES": "/evil"}, CodeEnvRefused},
		{"Python start-up", map[string]string{"PYTHONSTARTUP": "/evil.py"}, CodeEnvRefused},
		{"Python path", map[string]string{"pythonpath": "/evil"}, CodeEnvRefused},
		{"library that CUDA loads", map[string]string{"CUDA_INJECTION64_PATH": "/evil.dll"}, CodeEnvRefused},
		{"library that CUDA loads, in another case", map[string]string{"cuda_injection64_path": "/evil.dll"}, CodeEnvRefused},
		{"library that CUDA loads, the other word size", map[string]string{"CUDA_INJECTION32_PATH": "/evil.dll"}, CodeEnvRefused},
		{"the prefix of a pattern alone", map[string]string{"LLAMA_ARG_": "x"}, CodeEnvRefused},

		{"empty name", map[string]string{"": "x"}, CodeEnvInvalid},
		{"name with an equals sign", map[string]string{"A=B": "x"}, CodeEnvInvalid},
		{"name with a blank", map[string]string{"A B": "x"}, CodeEnvInvalid},
		{"name that starts with a digit", map[string]string{"1A": "x"}, CodeEnvInvalid},
		{"name with a NUL", map[string]string{"A\x00": "x"}, CodeEnvInvalid},
		{"name that is not ASCII", map[string]string{"N\u00c4ME": "x"}, CodeEnvInvalid},
		{"value with a NUL", map[string]string{"STUB_LOG": "a\x00b"}, CodeEnvInvalid},
		{"value with a line feed", map[string]string{"STUB_LOG": "a\nLD_PRELOAD=/evil"}, CodeEnvInvalid},
		{"value that is too long", map[string]string{"STUB_LOG": strings.Repeat("a", MaxValueLen+1)}, CodeEnvInvalid},

		{"plain variable", map[string]string{"STUB_LOG": "quiet"}, ""},
		{"plain variable that looks like a pattern", map[string]string{"LLAMA_LOG": "1"}, ""},
		{"plain variable of CUDA", map[string]string{"CUDA_VISIBLE_DEVICES": "0"}, ""},
		{"name that only starts like a refused name", map[string]string{"STUB_CONFIG_DIR": "x"}, ""},
		{"empty value", map[string]string{"STUB_LOG": ""}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, err := BuildEnv(hostileBase(), spec(tt.extra))
			if got := CodeOf(err); got != tt.want {
				t.Fatalf("code = %q (%v), want %q", got, err, tt.want)
			}
			if err != nil && env != nil {
				t.Error("a refused environment must not come back")
			}
			if err != nil && len(err.Error()) > 400 {
				t.Errorf("the message has %d bytes: it must not repeat a long value", len(err.Error()))
			}
		})
	}
}

// A variable that a recipe may not set must not reach the engine from the
// shell that started Spork either. The names an adapter inherits and the
// allow-list of system variables do not let one through.
func TestBuildEnvInheritsNoRefusedVariable(t *testing.T) {
	base := append(hostileBase(), "STUB_CONFIG=/somewhere/else.yaml", "llama_arg_host=0.0.0.0")
	env, err := BuildEnv(base, EnvSpec{
		Inherit: []string{
			"LLAMA_ARG_PORT", "llama_arg_host", "LLAMA_API_KEY", "STUB_CONFIG",
			"LD_PRELOAD", "PYTHONPATH", "CUDA_INJECTION64_PATH", "CUDA_VISIBLE_DEVICES",
		},
		Refuse: []string{"LLAMA_ARG_*", "LLAMA_API_KEY", "stub_config"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := envMap(t, env)
	for name := range got {
		switch upper := strings.ToUpper(name); {
		case strings.HasPrefix(upper, "LLAMA_"), upper == "STUB_CONFIG", upper == "LD_PRELOAD",
			upper == "PYTHONPATH", strings.HasPrefix(upper, "CUDA_INJECTION"):
			t.Errorf("the refused variable %s came in from the base environment", name)
		}
	}
	// A variable that is inherited and not refused still comes in.
	if got["CUDA_VISIBLE_DEVICES"] != "0" || got["Path"] == "" {
		t.Errorf("an inherited variable or a system variable is missing: %q", env)
	}

	// The adapter itself may set a variable that a recipe may not set.
	env, err = BuildEnv(base, EnvSpec{
		Refuse: []string{"LLAMA_API_KEY"},
		Set:    map[string]string{"LLAMA_API_KEY": testKey, "PYTHONUNBUFFERED": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got = envMap(t, env)
	if got["LLAMA_API_KEY"] != testKey || got["PYTHONUNBUFFERED"] != "1" {
		t.Error("the adapter could not set a variable that it refuses in a recipe")
	}
}

// No name and no pattern of an adapter takes a system variable away from the
// engine. A program that has lost its path or its temp folder does not
// start, and nothing says why.
func TestBuildEnvRefuseDropsNoSystemVariable(t *testing.T) {
	base := append(hostileBase(), "TMP=/tmp/user", "PathExt=.EXE", "ProgramFiles(x86)=/programs", "PORTABLE_SETTING=1")
	want, err := BuildEnv(base, EnvSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 9 {
		t.Fatalf("the environment with no refused name has %d entries, want the 9 system variables of the base: %q", len(want), want)
	}
	tests := map[string][]string{
		"the names of system variables":    {"TEMP", "LANG", "USERPROFILE", "PROGRAMFILES(X86)"},
		"names in another case":            {"path", "systemroot", "Home", "tmp"},
		"prefixes that match some of them": {"P*", "TEMP*", "S*", "us*"},
		"a prefix that is a whole name":    {"PATH*", "LANG*"},
		"every name":                       {"*"},
	}
	for name, refuse := range tests {
		// The adapter inherits a variable that its own pattern refuses. The
		// pattern still does its work there.
		got, err := BuildEnv(base, EnvSpec{Inherit: []string{"PORTABLE_SETTING"}, Refuse: append(refuse, "PORTABLE_*")})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the environment is\n%q\nwant every system variable of the base and nothing else\n%q", name, got, want)
		}
	}

	// A recipe still cannot set a system variable, and the message says why.
	_, err = BuildEnv(base, EnvSpec{Refuse: []string{"P*"}, Extra: map[string]string{"Path": "/evil"}})
	if CodeOf(err) != CodeEnvRefused || !strings.Contains(err.Error(), "system variable") {
		t.Errorf("a recipe that sets the path: %v, want the code %q and a message that names the system variable", err, CodeEnvRefused)
	}
	// The pattern still refuses the other names that it matches.
	_, err = BuildEnv(base, EnvSpec{Refuse: []string{"P*"}, Extra: map[string]string{"PORTABLE_SETTING": "1"}})
	if CodeOf(err) != CodeEnvRefused {
		t.Errorf("a recipe that sets a refused variable: %v, want the code %q", err, CodeEnvRefused)
	}
}

func TestSystemEnv(t *testing.T) {
	names := SystemEnv()
	for _, want := range []string{"PATH", "PATHEXT", "SYSTEMROOT", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "HOME", "TMPDIR"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s is not a system variable", want)
		}
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if name != strings.ToUpper(name) || name == "" {
			t.Errorf("the name %q is not in upper case", name)
		}
		if seen[name] {
			t.Errorf("the name %q is in the list twice", name)
		}
		seen[name] = true
		// Every engine gets these variables, so none of them may load code or
		// carry a credential.
		if loadsCode(name) {
			t.Errorf("the system variable %s makes a program load code", name)
		}
		for _, word := range []string{"TOKEN", "KEY", "SECRET", "PASSWORD", "PROXY", "CREDENTIAL"} {
			if strings.Contains(name, word) {
				t.Errorf("the system variable %s reads like one that carries a credential", name)
			}
		}
	}

	// A caller cannot change the list for the next caller.
	names[0] = "CHANGED"
	if SystemEnv()[0] == "CHANGED" {
		t.Error("SystemEnv returns one shared list")
	}
}

func TestBuildEnvReportsEveryProblem(t *testing.T) {
	_, err := BuildEnv(nil, EnvSpec{Extra: map[string]string{"PATH": "x", "A B": "y", "LD_AUDIT": "z", "OK_NAME": "fine"}})
	all := Errors(err)
	if len(all) != 3 {
		t.Fatalf("got %d errors, want 3: %v", len(all), err)
	}
	if all[0].Key != "A B" || all[1].Key != "LD_AUDIT" || all[2].Key != "PATH" {
		t.Errorf("the errors are not in name order: %v", err)
	}
}

func TestBuildEnvChecksTheAdaptersOwnVariables(t *testing.T) {
	if _, err := BuildEnv(nil, EnvSpec{Set: map[string]string{"BAD NAME": "x"}}); CodeOf(err) != CodeEnvInvalid {
		t.Errorf("a bad name of the adapter: code = %q, want %q", CodeOf(err), CodeEnvInvalid)
	}
	_, err := BuildEnv(nil, EnvSpec{Set: map[string]string{"STUB_KEY": "secret\nvalue-that-must-not-leak"}})
	if CodeOf(err) != CodeEnvInvalid {
		t.Fatalf("a bad value of the adapter: code = %q, want %q", CodeOf(err), CodeEnvInvalid)
	}
	if strings.Contains(err.Error(), "must-not-leak") {
		t.Error("the message repeats the value, which can be a key")
	}
}

func TestBuildEnvWithNothing(t *testing.T) {
	env, err := BuildEnv(nil, EnvSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if len(env) != 0 {
		t.Errorf("an empty base gave %q", env)
	}
}

func TestCheckEnvName(t *testing.T) {
	for _, name := range []string{"A", "_A", "a_b_2", "HF_HOME", strings.Repeat("A", 128)} {
		if err := CheckEnvName(name); err != nil {
			t.Errorf("CheckEnvName(%q) = %v, want no error", name, err)
		}
	}
	for _, name := range []string{"", "2A", "A-B", "A.B", "A=B", "A B", "A\n", strings.Repeat("A", 129)} {
		if err := CheckEnvName(name); CodeOf(err) != CodeEnvInvalid {
			t.Errorf("CheckEnvName(%q): code = %q, want %q", name, CodeOf(err), CodeEnvInvalid)
		}
	}
}
