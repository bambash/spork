package enginetest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// plan returns the plan for the request of the fixtures. It reports a
// failure and returns false when the adapter refuses the request.
func (h *harness) plan(r *report) (engine.LaunchRequest, engine.LaunchPlan, bool) {
	req := h.request()
	plan, err := h.e.Plan(context.Background(), req)
	if err != nil {
		r.failf("Plan refused the request of the fixtures: %v", err)
		return req, engine.LaunchPlan{}, false
	}
	return req, plan, true
}

// describe returns a plan as text for a failure message. The plan masks its
// secrets when it is written as JSON.
func describe(plan engine.LaunchPlan) string {
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return "a plan that cannot be shown: " + err.Error()
	}
	return string(data)
}

// checkPlan: the plan for a valid request passes the shared check, on both
// loopback addresses, and Plan writes nothing.
func checkPlan(h *harness, r *report) {
	req, plan, ok := h.plan(r)
	if !ok {
		return
	}
	if err := engine.CheckPlan(req, plan); err != nil {
		r.failf("the plan breaks a rule that holds for every engine: %v", err)
	}
	if _, err := os.Stat(req.InstanceDir); err == nil {
		r.failf("Plan created the instance folder: Plan writes nothing, the files belong in LaunchPlan.Files")
	}

	// The address of version six has colons of its own. An adapter that
	// joins the host and the port by hand gives the engine a wrong listener.
	six := h.request()
	six.Host = "::1"
	sixPlan, err := h.e.Plan(context.Background(), six)
	if err != nil {
		r.failf("Plan refused the loopback address ::1: %v", err)
		return
	}
	if err := engine.CheckPlan(six, sixPlan); err != nil {
		r.failf("the plan for the loopback address ::1 breaks a rule that holds for every engine: %v", err)
	}
}

// checkPlanDeterministic: the same request gives the same plan, whatever the
// order of the environment and of the maps.
func checkPlanDeterministic(h *harness, r *report) {
	_, first, ok := h.plan(r)
	if !ok {
		return
	}
	// Go walks a map in a new order each time. Several rounds give an
	// adapter that depends on the order a chance to show it.
	for range 20 {
		req := h.request()
		slices.Reverse(req.BaseEnv)
		again, err := h.e.Plan(context.Background(), req)
		if err != nil {
			r.failf("Plan refused the same request the second time: %v", err)
			return
		}
		if !reflect.DeepEqual(again, first) {
			r.failf("Plan gives two different plans for the same request:\n%s\n%s", describe(first), describe(again))
			return
		}
	}
}

// checkPlanLeavesRequestAlone: Plan does not change the request.
func checkPlanLeavesRequestAlone(h *harness, r *report) {
	req, before := h.request(), h.request()
	if _, err := h.e.Plan(context.Background(), req); err != nil {
		r.failf("Plan refused the request of the fixtures: %v", err)
		return
	}
	va, vb := reflect.ValueOf(req), reflect.ValueOf(before)
	for i := range va.NumField() {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			r.failf("Plan changed the field %s of the request it was given", va.Type().Field(i).Name)
		}
	}
}

// checkPlanManagedLast: the listener is among the managed arguments at the
// end, and no option of the recipe can follow or change them.
func checkPlanManagedLast(h *harness, r *report) {
	req, plan, ok := h.plan(r)
	if !ok {
		return
	}
	if plan.ManagedArgs <= 0 || plan.ManagedArgs > len(plan.Args) {
		r.failf("the plan counts %d managed arguments and has %d arguments", plan.ManagedArgs, len(plan.Args))
		return
	}
	tail := plan.Args[len(plan.Args)-plan.ManagedArgs:]
	port := strconv.Itoa(req.Port)
	together := slices.Contains(tail, net.JoinHostPort(req.Host, port))
	apart := slices.Contains(tail, req.Host) && slices.Contains(tail, port)
	if !together && !apart {
		r.failf("the host and the port are not among the managed arguments at the end: %q", tail)
	}
	for _, key := range req.Options.Keys() {
		if slices.Contains(tail, "--"+key) {
			r.failf("the option %q of the recipe is among the managed arguments", key)
		}
	}

	// The managed arguments are the same for every recipe.
	bare := h.request()
	bare.Options = engine.Options{}
	barePlan, err := h.e.Plan(context.Background(), bare)
	if err != nil {
		r.failf("Plan refused the request with no options: %v", err)
		return
	}
	if barePlan.ManagedArgs != plan.ManagedArgs || barePlan.ManagedArgs > len(barePlan.Args) ||
		!slices.Equal(barePlan.Args[len(barePlan.Args)-barePlan.ManagedArgs:], tail) {
		r.failf("the managed arguments change with the options of the recipe")
	}
}

// optionArgs returns the arguments in front of the managed ones, from the
// plan for the request of the fixtures with one option set.
func (h *harness) optionArgs(key string, v engine.Value, without string) ([]string, error) {
	req := h.request()
	req.Options[key] = v
	// The fixtures must not say anything else about the switch.
	delete(req.Options, without)
	plan, err := h.e.Plan(context.Background(), req)
	if err != nil {
		return nil, err
	}
	if plan.ManagedArgs < 0 || plan.ManagedArgs > len(plan.Args) {
		return plan.Args, nil
	}
	return plan.Args[:len(plan.Args)-plan.ManagedArgs], nil
}

// checkPlanSwitches: a switch of the schema that a recipe turns off is off
// in the engine. The plan holds the option that turns it off, or holds
// nothing when the engine has the switch off by default. A switch that
// nothing can turn off refuses the value false: a plan that left the option
// out would leave the switch on. A recipe cannot set a switch together with
// the option that turns it off: the plan would hold both.
func checkPlanSwitches(h *harness, r *report) {
	for _, st := range h.e.Schema(h.fx.Capabilities).Settings {
		if st.Type != engine.TypeBool {
			continue
		}
		on, off := "--"+st.Key, "--"+st.Off

		args, err := h.optionArgs(st.Key, engine.Bool(true), st.Off)
		switch {
		case err != nil:
			r.failf("Plan refused the switch %q set to true: %v", st.Key, err)
		case !slices.Contains(args, on):
			r.failf("the plan for the switch %q set to true does not hold %s among the options", st.Key, on)
		case st.Off != "" && slices.Contains(args, off):
			r.failf("the plan for the switch %q set to true holds %s, which turns it off", st.Key, off)
		}

		if st.Off != "" {
			h.wantRefusal(r, fmt.Sprintf("the switch %q set together with %q, the option that turns it off", st.Key, st.Off),
				engine.CodeOptionValueInvalid, func(req *engine.LaunchRequest) {
					req.Options[st.Key] = engine.Bool(true)
					req.Options[st.Off] = engine.Bool(true)
				})
		}

		onByDefault, _ := st.Default.AsBool()
		if st.Off == "" && onByDefault {
			h.wantRefusal(r, fmt.Sprintf("the switch %q set to false, which the engine has on by default and which no option turns off", st.Key),
				engine.CodeOptionValueInvalid, func(req *engine.LaunchRequest) { req.Options[st.Key] = engine.Bool(false) })
			continue
		}
		args, err = h.optionArgs(st.Key, engine.Bool(false), st.Off)
		switch {
		case err != nil:
			r.failf("Plan refused the switch %q set to false: %v", st.Key, err)
		case slices.Contains(args, on):
			r.failf("the plan for the switch %q set to false holds %s, which turns it on", st.Key, on)
		case st.Off != "" && !slices.Contains(args, off):
			r.failf("the plan for the switch %q set to false does not hold %s among the options: build the arguments with engine.Args and the schema", st.Key, off)
		}
	}
}

// checkPlanNoSecretInArguments: the key is never part of the command line.
func checkPlanNoSecretInArguments(h *harness, r *report) {
	_, plan, ok := h.plan(r)
	if !ok {
		return
	}
	for i, arg := range plan.Args {
		if strings.Contains(arg, Key) {
			r.failf("argument %d holds the engine key: every user of the machine can read a command line", i+1)
		}
	}
	if strings.Contains(plan.Executable, Key) || strings.Contains(plan.Dir, Key) {
		r.failf("the program path or the working directory holds the engine key")
	}
}

// checkPlanKeyDelivery: the key travels in the environment or in a file
// that only the user can read, in exactly one of the two.
func checkPlanKeyDelivery(h *harness, r *report) {
	_, plan, ok := h.plan(r)
	if !ok {
		return
	}
	var inEnv []string
	for _, entry := range plan.Env {
		if name, value, _ := strings.Cut(entry, "="); strings.Contains(value, Key) {
			inEnv = append(inEnv, name)
		}
	}
	var inFiles []engine.PlanFile
	for _, f := range plan.Files {
		if strings.Contains(f.Secret.Reveal(), Key) {
			inFiles = append(inFiles, f)
		}
		// A plain content shows when the file is printed or logged.
		if strings.Contains(f.Content, Key) {
			r.failf("the file %s holds the engine key in its plain content: a file with the key holds it in PlanFile.Secret, as engine.KeyFile does", filepath.Base(f.Path))
		}
	}
	listed := slices.ContainsFunc(plan.Secrets, func(s engine.Secret) bool { return s.Reveal() == Key })
	if !listed {
		r.failf("the plan does not list the engine key in Secrets, so the key is not masked")
	}

	switch plan.KeyDelivery {
	case engine.KeyByEnv:
		if len(inEnv) != 1 || len(inFiles) != 0 {
			r.failf("the plan says that the key travels in the environment: %d variables and %d files hold it, want 1 and 0", len(inEnv), len(inFiles))
			return
		}
		// A recipe must not be able to replace the key. Windows compares
		// the names of variables without case.
		for _, name := range []string{inEnv[0], strings.ToLower(inEnv[0])} {
			h.wantRefusal(r, fmt.Sprintf("a recipe that sets the key variable as %q", name), engine.CodeEnvRefused,
				func(req *engine.LaunchRequest) { req.Env[name] = "enginetest-another-value" })
		}
	case engine.KeyByFile:
		if len(inFiles) != 1 || len(inEnv) != 0 {
			r.failf("the plan says that the key travels in a file: %d files and %d variables hold it, want 1 and 0", len(inFiles), len(inEnv))
			return
		}
		file := inFiles[0]
		if file.Mode.Perm()&0o077 != 0 {
			r.failf("the key file has the mode %o: other users must have no access, use 0600", file.Mode.Perm())
		}
		if !mentions(plan, file.Path) {
			r.failf("the plan writes the key file and never tells the engine its path")
		}
	default:
		r.failf("the plan has the key delivery %q, want %q or %q", plan.KeyDelivery, engine.KeyByEnv, engine.KeyByFile)
	}
}

// mentions reports whether an argument, a variable or another file of the
// plan holds the path.
func mentions(plan engine.LaunchPlan, path string) bool {
	holds := func(text string) bool { return strings.Contains(text, path) }
	if slices.ContainsFunc(plan.Args, holds) || slices.ContainsFunc(plan.Env, holds) {
		return true
	}
	return slices.ContainsFunc(plan.Files, func(f engine.PlanFile) bool {
		return f.Path != path && (holds(f.Content) || holds(f.Secret.Reveal()))
	})
}

// showing is one way of showing a value, and the text that it gives.
type showing struct{ how, text string }

// showings returns a value in the ways that code shows one by accident: the
// verbs of fmt, an error that wraps it, both handlers of slog, and JSON.
func showings(value any) []showing {
	var out []showing
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		out = append(out, showing{"the verb " + verb, fmt.Sprintf(verb, value)})
	}
	out = append(out, showing{"an error", fmt.Errorf("write %v", value).Error()})
	var text, structured bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("enginetest", slog.Any("value", value))
	slog.New(slog.NewJSONHandler(&structured, nil)).Info("enginetest", slog.Any("value", value))
	out = append(out, showing{"the text log", text.String()}, showing{"the JSON log", structured.String()})
	if data, err := json.Marshal(value); err == nil {
		out = append(out, showing{"JSON", string(data)})
	}
	return out
}

// checkPlanMasked: no way of showing the plan shows the key. The files of
// the plan do not show it either when they are taken out of the plan. The
// plan itself holds the key and never the mask, and it is no masked copy.
func checkPlanMasked(h *harness, r *report) {
	_, plan, ok := h.plan(r)
	if !ok {
		return
	}
	shown := append(showings(plan),
		showing{"String()", plan.String()},
		showing{"CommandLine", engine.CommandLine(plan)},
	)
	masked := engine.MaskSecrets(plan)
	shown = append(shown,
		showing{"the arguments of MaskSecrets", strings.Join(masked.Args, "\n")},
		showing{"the environment of MaskSecrets", strings.Join(masked.Env, "\n")},
	)
	for _, f := range masked.Files {
		shown = append(shown, showing{"a file of MaskSecrets", f.Path + "\n" + f.Content + "\n" + f.Secret.Reveal()})
	}
	for _, s := range shown {
		if strings.Contains(s.text, Key) {
			r.failf("the plan with %s shows the engine key: list the key in LaunchPlan.Secrets", s.how)
		}
	}

	// A part of a plan has no list of secrets to mask with. The files are
	// safe when they hold the key as a Secret. The environment is not safe
	// when it is taken alone, and LaunchPlan says so.
	parts := []struct {
		what  string
		value any
	}{{"plan.Files", plan.Files}}
	for i, f := range plan.Files {
		parts = append(parts, struct {
			what  string
			value any
		}{fmt.Sprintf("plan.Files[%d]", i), f})
	}
	for _, part := range parts {
		var leaks []string
		for _, s := range showings(part.value) {
			if strings.Contains(s.text, Key) {
				leaks = append(leaks, s.how)
			}
		}
		if len(leaks) > 0 {
			r.failf("%s taken alone shows the engine key with %s: a file with the key holds it in PlanFile.Secret, as engine.KeyFile does",
				part.what, strings.Join(leaks, ", "))
		}
	}

	// A plan never holds the mask. The mask gets into a plan in two ways:
	// the adapter returns a masked copy, or it writes the print of a secret
	// where the secret belongs. An engine that was started from such a plan
	// would have the mask as its key, which is a text of the source code, or
	// no key at all. The caller masks a plan when it shows it.
	const noMask = "a plan holds the key itself and never the mask. Do not return a masked copy, and use Reveal where the key belongs"
	// A plan from Plan can be started. A masked copy cannot, whatever its
	// fields hold: it is the result of MaskSecrets, a plan that was read
	// back from JSON, or a copy of one of the two that the adapter filled.
	if plan.IsMasked() {
		r.failf("Plan returned a masked copy of a plan, which is for reading only: build a new plan for every request, and do not start from the result of MaskSecrets or from a plan that was read back from JSON")
	}
	for i, s := range plan.Secrets {
		if s.IsMasked() {
			r.failf("secret %d of the plan is masked: %s", i+1, noMask)
		}
	}
	texts := []showing{{"the program path", plan.Executable}, {"the working directory", plan.Dir}}
	for i, arg := range plan.Args {
		texts = append(texts, showing{fmt.Sprintf("argument %d", i+1), arg})
	}
	for _, entry := range plan.Env {
		name, _, _ := strings.Cut(entry, "=")
		texts = append(texts, showing{"the variable " + name, entry})
	}
	for _, f := range plan.Files {
		what := "the file " + filepath.Base(f.Path)
		if f.Secret.IsMasked() {
			r.failf("%s holds a masked secret: %s", what, noMask)
		}
		texts = append(texts, showing{what, f.Path + "\n" + f.Content})
	}
	for _, text := range texts {
		if strings.Contains(text.text, engine.Mask) {
			r.failf("%s holds the mask: %s", text.how, noMask)
		}
	}
}

// checkPlanEnvironment: the engine gets the system variables and the
// variables of the recipe, and nothing else of the Spork process.
func checkPlanEnvironment(h *harness, r *report) {
	_, plan, ok := h.plan(r)
	if !ok {
		return
	}
	values := make(map[string]string, len(plan.Env))
	for _, entry := range plan.Env {
		name, value, _ := strings.Cut(entry, "=")
		values[strings.ToUpper(name)] = value
		if strings.Contains(value, leakMarker) {
			r.failf("the variable %s of the Spork process reached the engine: build the environment with engine.BuildEnv", name)
		}
	}
	if path, ok := values["PATH"]; !ok || !strings.Contains(path, basePath) {
		r.failf("the PATH of the Spork process did not reach the engine: a program needs it to find its libraries")
	}
	if values["SYSTEMROOT"] != baseSystemRoot {
		r.failf("the system variable SystemRoot did not reach the engine: a Windows program cannot open a socket without it")
	}
	// An adapter may give the engine folders of its own. It may not leave
	// the engine without them.
	for _, name := range []string{"TEMP", "USERPROFILE"} {
		if _, ok := values[name]; !ok {
			r.failf("the engine has no variable %s: a program needs the temp folder and the profile folder of the user", name)
		}
	}
	for name, want := range h.fx.Env {
		if got, ok := values[strings.ToUpper(name)]; !ok || got != want {
			r.failf("the variable %q of the recipe did not reach the engine", name)
		}
	}
}

// checkPlanFiles: WriteFiles accepts the plan, as it must before every
// start, and the files of the plan are written inside the instance folder.
func checkPlanFiles(h *harness, r *report) {
	dir := filepath.Join(h.dir, "files-instance")
	req := h.request()
	req.InstanceDir = dir
	plan, err := h.e.Plan(context.Background(), req)
	if err != nil {
		r.failf("Plan refused the request of the fixtures: %v", err)
		return
	}
	if err := plan.WriteFiles(dir); err != nil {
		r.failf("the files of the plan cannot be written: %v", err)
		return
	}
	for _, f := range plan.Files {
		want := f.Content
		if !f.Secret.IsZero() {
			want = f.Secret.Reveal()
		}
		data, err := os.ReadFile(f.Path)
		if err != nil || string(data) != want {
			r.failf("the file %s does not hold the content of the plan after it was written", filepath.Base(f.Path))
		}
	}
}
