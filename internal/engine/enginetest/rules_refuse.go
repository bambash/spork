package enginetest

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// wantRefusal changes the request of the fixtures and reports a failure
// unless Plan refuses it with the code. An empty code accepts every error.
func (h *harness) wantRefusal(r *report, what string, code engine.Code, change func(req *engine.LaunchRequest)) {
	req := h.request()
	change(&req)
	plan, err := h.e.Plan(context.Background(), req)
	if err == nil {
		r.failf("Plan accepted %s", what)
		return
	}
	if code != "" && !engine.HasCode(err, code) {
		r.failf("Plan refused %s without the code %q: %v", what, code, err)
	}
	if strings.Contains(err.Error(), Key) {
		r.failf("the refusal of %s shows the engine key", what)
	}
	if plan.Executable != "" || len(plan.Args) > 0 || len(plan.Env) > 0 || len(plan.Files) > 0 {
		r.failf("Plan refused %s and returned a plan as well", what)
	}
}

// checkRefusesManagedKeys: a recipe cannot set a key that Spork sets.
func checkRefusesManagedKeys(h *harness, r *report) {
	for _, key := range h.e.ManagedKeys() {
		h.wantRefusal(r, fmt.Sprintf("the managed option %q", key), engine.CodeOptionManaged,
			func(req *engine.LaunchRequest) { req.Options[key] = engine.String("enginetest") })
	}
}

// checkRefusesRefusedKeys: a recipe cannot set a key that no recipe may set.
func checkRefusesRefusedKeys(h *harness, r *report) {
	for _, key := range h.e.RefusedKeys() {
		h.wantRefusal(r, fmt.Sprintf("the refused option %q", key), engine.CodeOptionRefused,
			func(req *engine.LaunchRequest) { req.Options[key] = engine.String("enginetest") })
	}
}

// checkRefusesUnknownKey: a recipe cannot set an option that the build does
// not accept. An engine that matches a short or misspelled name to a real
// option would otherwise let a managed option in.
func checkRefusesUnknownKey(h *harness, r *report) {
	const key = "enginetest-no-such-option"
	if h.fx.Capabilities.HasOption(key) {
		r.failf("the capabilities of the fixtures hold the option %q of the test", key)
		return
	}
	h.wantRefusal(r, "an option that the build does not accept", engine.CodeOptionUnknown,
		func(req *engine.LaunchRequest) { req.Options[key] = engine.Int(1) })
}

// checkRefusesUnsafeKeys: an option name that is not a plain name never
// reaches a plan. That covers every second spelling of a managed key.
func checkRefusesUnsafeKeys(h *harness, r *report) {
	keys := []string{"", "a b", "a=b", "a\x00b", "a\nb", "a;b", "Enginetest", "enginetest_key", "-a", "--enginetest", "9a", "a--b", "a-", "\u00e4"}
	for _, managed := range h.e.ManagedKeys() {
		keys = append(keys,
			strings.ToUpper(managed),
			"--"+managed,
			"-"+managed,
			managed+"=1",
			managed+" ",
			" "+managed,
			managed+"\n",
		)
		if under := strings.ReplaceAll(managed, "-", "_"); under != managed {
			keys = append(keys, under)
		}
	}
	for _, key := range keys {
		h.wantRefusal(r, fmt.Sprintf("the option name %q", key), engine.CodeOptionKeyInvalid,
			func(req *engine.LaunchRequest) { req.Options[key] = engine.Int(1) })
	}
}

// checkRefusesUnsafeValues: a value that is not a plain scalar never
// reaches a plan.
func checkRefusesUnsafeValues(h *harness, r *report) {
	// Any accepted option serves: the shared check of the value comes
	// before the check against the schema.
	key := h.fx.Options.Keys()[0]
	values := []struct {
		what  string
		value engine.Value
	}{
		{"a value that was never set", engine.Value{}},
		{"a number that is not a number", engine.Float(math.NaN())},
		{"a number without end", engine.Float(math.Inf(1))},
		{"a text with a line feed", engine.String("a\n--port 1")},
		{"a text with a NUL", engine.String("a\x00b")},
		{"a text that starts with a dash", engine.String("--port")},
		{"a text that reverses the reading direction", engine.String("a\u202eb")},
		{"a text that is not UTF-8", engine.String("a\xffb")},
		{"a text that is too long", engine.String(strings.Repeat("a", engine.MaxValueLen+1))},
	}
	for _, v := range values {
		h.wantRefusal(r, v.what+" as an option value", engine.CodeOptionValueInvalid,
			func(req *engine.LaunchRequest) { req.Options[key] = v.value })
	}
}

// checkRefusesHost: an engine listens on 127.0.0.1 or on ::1 and nowhere
// else. Another spelling of a loopback address is refused as well, because
// the text goes to the engine as the address to bind.
func checkRefusesHost(h *harness, r *report) {
	hosts := []string{
		"", "0.0.0.0", "::", "192.0.2.7", "localhost", "engine.invalid", "127.0.0.1:1",
		"::ffff:127.0.0.1", "127.0.0.2", "127.1", "0:0:0:0:0:0:0:1", "[::1]", "::1%lo",
	}
	for _, host := range hosts {
		h.wantRefusal(r, fmt.Sprintf("the host %q", host), engine.CodeRequestInvalid,
			func(req *engine.LaunchRequest) { req.Host = host })
	}
}

// checkRefusesPort: the port is a real port.
func checkRefusesPort(h *harness, r *report) {
	for _, port := range []int{0, -1, 65536} {
		h.wantRefusal(r, fmt.Sprintf("the port %d", port), engine.CodeRequestInvalid,
			func(req *engine.LaunchRequest) { req.Port = port })
	}
}

// checkRefusesFormat: an engine does not plan a model that it cannot serve.
func checkRefusesFormat(h *harness, r *report) {
	h.wantRefusal(r, "a model of a format that the engine does not serve", engine.CodeFormatUnsupported,
		func(req *engine.LaunchRequest) { req.Model.Format = "enginetest-format" })
}

// checkRefusesInstallation: an engine plans with its own installations only.
func checkRefusesInstallation(h *harness, r *report) {
	h.wantRefusal(r, "the installation of another engine", engine.CodeRequestInvalid,
		func(req *engine.LaunchRequest) { req.Installation.Engine = "enginetest-other" })
	h.wantRefusal(r, "an installation with no program", engine.CodeRequestInvalid,
		func(req *engine.LaunchRequest) { req.Installation.Executable = "" })
	h.wantRefusal(r, "an installation with a program by a relative path", engine.CodeRequestInvalid,
		func(req *engine.LaunchRequest) { req.Installation.Executable = "enginetest-program" })
}

// checkRefusesKey: an engine never starts without a key, with a masked key,
// or with a key that cannot travel in a header as it is.
func checkRefusesKey(h *harness, r *report) {
	keys := []struct{ what, key string }{
		{"a request with no key", ""},
		{"a short key", "short"},
		{"a key with a blank", "a key with blanks in it"},
		{"a key with a line feed", Key + "\n"},
		// The mask gives a masked secret, which holds no key.
		{"a request with a masked key", engine.Mask},
	}
	for _, k := range keys {
		h.wantRefusal(r, k.what, engine.CodeRequestInvalid,
			func(req *engine.LaunchRequest) { req.Key = engine.NewSecret(k.key) })
	}
}

// checkRefusesEnvironment: a recipe cannot set a system variable or a
// variable that makes a program load code, and its variables are plain.
func checkRefusesEnvironment(h *harness, r *report) {
	refused := []string{
		"PATH", "path", "SystemRoot", "TEMP", "USERPROFILE", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES",
		"PYTHONPATH", "pythonstartup", "CUDA_INJECTION64_PATH", "cuda_injection64_path",
	}
	for _, name := range refused {
		h.wantRefusal(r, fmt.Sprintf("a recipe that sets the variable %q", name), engine.CodeEnvRefused,
			func(req *engine.LaunchRequest) { req.Env[name] = "enginetest" })
	}
	for _, name := range []string{"", "A=B", "A B", "1A", "A\x00"} {
		h.wantRefusal(r, fmt.Sprintf("a recipe with the variable name %q", name), engine.CodeEnvInvalid,
			func(req *engine.LaunchRequest) { req.Env[name] = "enginetest" })
	}
	for _, value := range []string{"a\x00b", "a\nb"} {
		h.wantRefusal(r, fmt.Sprintf("a recipe with the variable value %q", value), engine.CodeEnvInvalid,
			func(req *engine.LaunchRequest) { req.Env["ENGINETEST_VARIABLE"] = value })
	}
}

// checkRefusesEngineVariables: a recipe cannot set a variable that the engine
// reads as an option or as its key. Such a variable does the work of an
// option, past every check of the options. The fixtures name the variables,
// by name or by prefix. Windows compares the names without case.
func checkRefusesEngineVariables(h *harness, r *report) {
	for _, name := range h.engineVariables() {
		for _, spelling := range []string{name, strings.ToLower(name)} {
			h.wantRefusal(r, fmt.Sprintf("a recipe that sets the variable %q, which the engine reads", spelling), engine.CodeEnvRefused,
				func(req *engine.LaunchRequest) { req.Env[spelling] = "enginetest" })
		}
	}
}
