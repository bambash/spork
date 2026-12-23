package engine

import (
	"maps"
	"slices"
	"strings"
)

// EnvSpec says how an adapter builds the environment of its engine.
//
// Engines read options and keys from the environment as well as from the
// command line: for example every LLAMA_ARG_ variable and LLAMA_API_KEY, or
// VLLM_API_KEY. Such a variable does the work of an option. A recipe that
// could set one could move the listener or replace the key, and no check of
// the options would see it. An adapter therefore names in Refuse every
// variable and every prefix that its engine reads in this way.
type EnvSpec struct {
	// Inherit names more variables to keep from the base environment,
	// besides the system variables that every engine gets. A recipe may
	// override them. A name that is refused is never kept.
	Inherit []string
	// Extra is the environment of the recipe.
	Extra map[string]string
	// Refuse lists the names that a recipe may not set. A name that ends
	// with "*" is a prefix: it matches every name with that start, as
	// "LLAMA_ARG_*" does. A refused name does not come in from the base
	// environment either.
	//
	// No entry takes a system variable away from the engine: the system
	// variables (SystemEnv) pass before this list is read. An entry that
	// matches one is still a defect of the adapter, because a prefix that
	// matches one refuses more recipes than it should. The contract test
	// finds such an entry in the list that the test of the adapter gives
	// it, and finds such a prefix in what Plan refuses. Build the list in
	// one function, and give the same list to BuildEnv and to the test.
	Refuse []string
	// Set is the adapter's own environment: the key, when the engine takes
	// it from the environment, and the switches the engine needs. It wins
	// over everything else, and a recipe may not name its variables. An
	// adapter can set a loader variable here, to a value that Spork made
	// (D1574-2).
	Set map[string]string
}

// BuildEnv returns the complete environment of an engine process, as
// "NAME=value" entries in name order.
//
// From base, the environment of the Spork process, it keeps only the system
// variables that a program needs to run (SystemEnv), and the names in
// spec.Inherit. Everything else is dropped, so no token, no proxy address
// with a password and no setting of another tool reaches an engine. It then
// adds the environment of the recipe, and last the adapter's own.
//
// A recipe cannot set a system variable, a variable the adapter sets, a
// variable the adapter refuses, or a variable that makes a program load
// code (the loader's, Python's and the one of CUDA). The last two kinds do
// not come in from base either, whatever spec.Inherit names: a variable
// that a recipe may not set must not reach the engine from the shell that
// started Spork. A system variable always comes in from base: no entry of
// spec.Refuse can drop it. Names compare without case, as Windows compares
// them.
func BuildEnv(base []string, spec EnvSpec) ([]string, error) {
	inherit := make(map[string]bool, len(spec.Inherit))
	for _, name := range spec.Inherit {
		inherit[strings.ToUpper(name)] = true
	}
	managed := make(map[string]bool, len(spec.Set))
	for name := range spec.Set {
		managed[strings.ToUpper(name)] = true
	}

	env := make(map[string]string)
	for _, entry := range base {
		// Windows keeps hidden entries that start with "=". They have no
		// name, and no engine needs them.
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			continue
		}
		upper := strings.ToUpper(name)
		switch {
		case isSystemEnv(upper):
			// The system variables come first, so that no pattern of the
			// adapter can take one away from the engine.
			env[upper] = entry
		case loadsCode(upper) || matchesEnv(spec.Refuse, upper):
			// Dropped, whatever spec.Inherit names.
		case inherit[upper]:
			env[upper] = entry
		}
	}

	var found problems
	for _, name := range slices.Sorted(maps.Keys(spec.Extra)) {
		value := spec.Extra[name]
		upper := strings.ToUpper(name)
		switch {
		case CheckEnvName(name) != nil:
			found.add(CodeEnvInvalid, CheckEnvName(name))
		case len(value) > MaxValueLen:
			found.add(CodeEnvInvalid, NewError(CodeEnvInvalid, name, "the value of environment variable %q is too long", name))
		case unsafeText(value) != "":
			found.add(CodeEnvInvalid, NewError(CodeEnvInvalid, name, "the value of environment variable %q %s", name, unsafeText(value)))
		case isSystemEnv(upper):
			found.add(CodeEnvRefused, NewError(CodeEnvRefused, name, "environment variable %q is a system variable and cannot be changed in a recipe", name))
		case managed[upper]:
			found.add(CodeEnvRefused, NewError(CodeEnvRefused, name, "environment variable %q is set by Spork and cannot be changed in a recipe", name))
		case loadsCode(upper) || matchesEnv(spec.Refuse, upper):
			found.add(CodeEnvRefused, NewError(CodeEnvRefused, name, "environment variable %q is not allowed in a recipe", name))
		default:
			env[upper] = name + "=" + value
		}
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Set)) {
		value := spec.Set[name]
		if err := CheckEnvName(name); err != nil {
			found.add(CodeEnvInvalid, err)
			continue
		}
		if reason := unsafeText(value); reason != "" {
			found.add(CodeEnvInvalid, NewError(CodeEnvInvalid, name, "the value of environment variable %q %s", name, reason))
			continue
		}
		env[strings.ToUpper(name)] = name + "=" + value
	}
	if err := found.err(); err != nil {
		return nil, err
	}

	out := make([]string, 0, len(env))
	for _, upper := range slices.Sorted(maps.Keys(env)) {
		out = append(out, env[upper])
	}
	return out, nil
}

// CheckEnvName reports whether the name of an environment variable is a
// plain name: letters, digits and underscores, not starting with a digit.
func CheckEnvName(name string) error {
	ok := name != "" && len(name) <= 128
	for i := 0; ok && i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c == '_':
		case c >= '0' && c <= '9':
			ok = i > 0
		default:
			ok = false
		}
	}
	if !ok {
		return NewError(CodeEnvInvalid, name,
			"environment variable name %s is not a plain name: use letters, digits and underscores, and do not start with a digit", shown(name))
	}
	return nil
}

// SystemEnv returns the names of the system variables, in upper case. Every
// engine inherits them from the Spork process. A recipe cannot set one, and
// no entry of EnvSpec.Refuse can drop one. Only the adapter's own
// environment (EnvSpec.Set) can replace one.
//
// The list holds what Windows and its runtimes need to start a program and
// find the user's folders, and the same for the systems the tests run on. It
// holds no variable that carries a credential or points at a network
// service.
func SystemEnv() []string {
	return []string{
		"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATH", "PATHEXT",
		"TEMP", "TMP", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
		"LOCALAPPDATA", "APPDATA", "PROGRAMDATA", "ALLUSERSPROFILE", "PUBLIC",
		"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432",
		"COMMONPROGRAMFILES", "COMMONPROGRAMFILES(X86)", "COMMONPROGRAMW6432",
		"USERNAME", "USERDOMAIN", "COMPUTERNAME", "OS", "DRIVERDATA",
		"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER",
		"PROCESSOR_LEVEL", "PROCESSOR_REVISION",
		"HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR",
	}
}

// isSystemEnv reports whether the variable is a system variable.
func isSystemEnv(upper string) bool {
	return slices.Contains(SystemEnv(), upper)
}

// loadsCode reports whether the variable makes a program load code: the
// dynamic loader's variables, Python's, and the variables that name a
// library for CUDA to load into every process that uses it
// (CUDA_INJECTION64_PATH). An adapter sets the ones its engine needs itself,
// to a value that Spork made (D1574-2).
func loadsCode(upper string) bool {
	for _, prefix := range []string{"LD_", "DYLD_", "PYTHON", "CUDA_INJECTION"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

func matchesEnv(patterns []string, upper string) bool {
	for _, p := range patterns {
		p = strings.ToUpper(p)
		if prefix, ok := strings.CutSuffix(p, "*"); ok {
			if strings.HasPrefix(upper, prefix) {
				return true
			}
		} else if p == upper {
			return true
		}
	}
	return false
}

// InstallInheritedNames returns the variables that an install of an engine keeps
// from the caller's environment, besides SystemEnv: the proxy settings and the
// two certificate variables. The uv environment of enginemgr and the install
// environment of the vLLM port both take this one list, so a change of it
// reaches each install at once.
func InstallInheritedNames() []string {
	return []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}
}
