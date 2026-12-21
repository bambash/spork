package enginetest

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// checkIdentity: an engine has a plain ID, a name and at least one format.
func checkIdentity(h *harness, r *report) {
	id := string(h.e.ID())
	if !isPlainID(id) {
		r.failf("ID() = %q: an ID starts with a lower-case letter and holds lower-case letters, digits and dashes", id)
	}
	if strings.TrimSpace(h.e.Name()) == "" {
		r.failf("Name() is empty")
	}
	formats := h.e.Formats()
	if len(formats) == 0 {
		r.failf("Formats() is empty: an engine serves at least one format")
	}
	for i, f := range formats {
		if f == "" {
			r.failf("Formats() holds an empty format")
		}
		if slices.Contains(formats[:i], f) {
			r.failf("Formats() holds %q twice", f)
		}
	}
	if sharesList(h.e.Formats) {
		r.failf("Formats() returns a list that it shares with its callers: return a new list on every call")
	}
}

func isPlainID(id string) bool {
	if id == "" || len(id) > 32 || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// sharesList reports whether a change to the list that get returns shows in
// the next list. An adapter is used by several goroutines, so a caller must
// not be able to change what another caller sees.
func sharesList[T ~string](get func() []T) bool {
	first := get()
	if len(first) == 0 {
		return false
	}
	want := slices.Clone(first)
	for i := range first {
		first[i] = "enginetest-changed"
	}
	return !slices.Equal(get(), want)
}

// checkKeys: the managed keys and the refused keys are plain names, and no
// key is in both lists.
func checkKeys(h *harness, r *report) {
	managed, refused := h.e.ManagedKeys(), h.e.RefusedKeys()
	if len(managed) == 0 {
		r.failf("ManagedKeys() is empty: every engine has a listener that Spork sets")
	}
	lists := []struct {
		name string
		keys []string
	}{{"ManagedKeys()", managed}, {"RefusedKeys()", refused}}
	for _, list := range lists {
		for i, key := range list.keys {
			if err := engine.CheckKey(key); err != nil {
				r.failf("%s holds %q, which is not a plain option name: give the name without the dashes in front", list.name, key)
			}
			if slices.Contains(list.keys[:i], key) {
				r.failf("%s holds %q twice", list.name, key)
			}
		}
	}
	for _, key := range managed {
		if slices.Contains(refused, key) {
			r.failf("%q is a managed key and a refused key: it can be one only", key)
		}
	}
	if sharesList(h.e.ManagedKeys) {
		r.failf("ManagedKeys() returns a list that it shares with its callers: return a new list on every call")
	}
	if sharesList(h.e.RefusedKeys) {
		r.failf("RefusedKeys() returns a list that it shares with its callers: return a new list on every call")
	}
}

// checkSchema: what the adapter declares for a recipe is sound. The schema
// offers only settings that the build accepts and that a recipe may set, and
// every setting is complete. The option that turns a switch off is held to
// the same limits as a setting. No variable that the adapter refuses in a
// recipe is a system variable, and no prefix that it refuses matches one.
func checkSchema(h *harness, r *report) {
	caps := h.fx.Capabilities
	schema := h.e.Schema(caps)
	managed, refused := h.e.ManagedKeys(), h.e.RefusedKeys()
	if len(schema.Settings) == 0 {
		r.failf("Schema() offers no setting for the capabilities of the fixtures")
	}
	seen := make(map[string]bool)
	for _, st := range schema.Settings {
		if err := engine.CheckKey(st.Key); err != nil {
			r.failf("the schema holds the key %q, which is not a plain option name", st.Key)
			continue
		}
		if seen[st.Key] {
			r.failf("the schema holds the setting %q twice", st.Key)
		}
		seen[st.Key] = true
		if slices.Contains(managed, st.Key) {
			r.failf("the schema offers %q, which is a managed key", st.Key)
		}
		if slices.Contains(refused, st.Key) {
			r.failf("the schema offers %q, which is a refused key", st.Key)
		}
		if !caps.HasOption(st.Key) {
			r.failf("the schema offers %q, which the build does not accept", st.Key)
		}
		checkSetting(st, r)
	}
	offs := make(map[string]string)
	for _, st := range schema.Settings {
		if st.Off == "" {
			continue
		}
		what := "the option " + strconv.Quote(st.Off) + ", which turns the switch " + strconv.Quote(st.Key) + " off,"
		if err := engine.CheckKey(st.Off); err != nil {
			r.failf("%s is not a plain option name: give the name without the dashes in front", what)
			continue
		}
		if st.Off == st.Key {
			r.failf("%s is the switch itself", what)
		}
		if slices.Contains(managed, st.Off) {
			r.failf("%s is a managed key", what)
		}
		if slices.Contains(refused, st.Off) {
			r.failf("%s is a refused key", what)
		}
		if !caps.HasOption(st.Off) {
			r.failf("%s is not an option that the build accepts", what)
		}
		// Two ways to say one thing can contradict each other in a recipe.
		if seen[st.Off] && st.Off != st.Key {
			r.failf("%s is a setting of the schema as well", what)
		}
		if other, twice := offs[st.Off]; twice {
			r.failf("%s turns the switch %q off as well", what, other)
		}
		offs[st.Off] = st.Key
	}
	// An engine needs its system variables. BuildEnv lets no entry take one
	// away, so an entry that matches one is too wide and refuses by mistake.
	for _, entry := range h.fx.RefusedEnv {
		if name, ok := systemVariable(entry); ok {
			r.failf("the adapter refuses the variable %q in a recipe, which matches the system variable %s: name the variables of the engine, or give a longer prefix", entry, name)
		}
	}
	// The list of the fixtures need not be the list of the adapter, so the
	// rule also reads what Plan refuses. A name that starts with the name of
	// a system variable is no variable of an engine. When Plan refuses it, a
	// prefix that the adapter refuses matches that system variable.
	var tooWide []string
	for _, name := range engine.SystemEnv() {
		probe := name + "ENGINETEST"
		if engine.CheckEnvName(probe) != nil {
			continue
		}
		req := h.request()
		req.Env[probe] = "enginetest"
		if _, err := h.e.Plan(context.Background(), req); engine.HasCode(err, engine.CodeEnvRefused) {
			tooWide = append(tooWide, probe)
		}
	}
	if len(tooWide) > 0 {
		r.failf("Plan refuses %d variables that only start like a system variable, %q among them: a prefix that the adapter refuses matches a system variable. Give a longer prefix", len(tooWide), tooWide[0])
	}
	if none := h.e.Schema(engine.Capabilities{}); len(none.Settings) != 0 {
		r.failf("Schema() offers %d settings for a build that accepts no option: the schema must follow the capabilities", len(none.Settings))
	}
	if !reflect.DeepEqual(h.e.Schema(caps), schema) {
		r.failf("Schema() gives two different schemas for the same capabilities")
	}
	for _, key := range h.fx.Options.Keys() {
		if st, ok := schema.Lookup(key); ok {
			if err := st.Check(h.fx.Options[key]); err != nil {
				r.failf("the option %q of the fixtures does not fit the schema: %v", key, err)
			}
		}
	}
}

// systemVariable returns the system variable that an entry of
// Fixtures.RefusedEnv matches, if there is one. An entry is a name, or a
// prefix that ends with "*". Names compare without case.
func systemVariable(entry string) (string, bool) {
	upper := strings.ToUpper(entry)
	prefix, isPrefix := strings.CutSuffix(upper, "*")
	for _, name := range engine.SystemEnv() {
		if name == upper || (isPrefix && strings.HasPrefix(name, prefix)) {
			return name, true
		}
	}
	return "", false
}

func checkSetting(st engine.Setting, r *report) {
	number := st.Type == engine.TypeInt || st.Type == engine.TypeFloat
	switch st.Type {
	case engine.TypeBool, engine.TypeInt, engine.TypeFloat, engine.TypeString, engine.TypeChoice, engine.TypePath:
	case engine.TypeJSON:
		if st.JSON == nil {
			r.failf("the setting %q is a JSON setting with no bounds", st.Key)
		} else if err := st.JSON.Validate(); err != nil {
			r.failf("the setting %q has bad JSON bounds: %v", st.Key, err)
		}
	default:
		r.failf("the setting %q has the unknown type %q", st.Key, st.Type)
	}
	if st.Type != engine.TypeJSON && st.JSON != nil {
		r.failf("the setting %q has JSON bounds and is not a JSON setting", st.Key)
	}
	if st.Group != engine.GroupSimple && st.Group != engine.GroupAdvanced {
		r.failf("the setting %q has the unknown group %q", st.Key, st.Group)
	}
	if strings.TrimSpace(st.Help) == "" {
		r.failf("the setting %q has no help text", st.Key)
	}
	if st.Type == engine.TypeChoice && len(st.Choices) == 0 {
		r.failf("the setting %q is a choice with no choices", st.Key)
	}
	if st.Type != engine.TypeChoice && len(st.Choices) > 0 {
		r.failf("the setting %q has choices and is not a choice", st.Key)
	}
	if st.Type != engine.TypeBool && st.Off != "" {
		r.failf("the setting %q names an option that turns it off and is not a switch", st.Key)
	}
	if !number && (st.Min.IsKnown() || st.Max.IsKnown()) {
		r.failf("the setting %q has a limit and is not a number", st.Key)
	}
	if !number && st.Unit != "" {
		r.failf("the setting %q has a unit and is not a number", st.Key)
	}
	lo, hasLo := st.Min.Get()
	hi, hasHi := st.Max.Get()
	if hasLo && hasHi && lo > hi {
		r.failf("the setting %q has a lower limit above its upper limit", st.Key)
	}
	if !st.Default.IsZero() {
		if err := st.Check(st.Default); err != nil {
			r.failf("the default of the setting %q does not fit the setting: %v", st.Key, err)
		}
	}
}

// checkProbe: Probe refuses a folder with no copy of the engine with the
// code CodeNotAnInstall, and describes the copy of the fixtures.
func checkProbe(h *harness, r *report) {
	ctx := context.Background()
	empty := filepath.Join(h.dir, "probe-empty")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		r.failf("create a folder for the test: %v", err)
		return
	}
	folders := []struct{ what, dir string }{
		{"an empty folder", empty},
		{"a folder that does not exist", filepath.Join(h.dir, "probe-missing")},
	}
	for _, f := range folders {
		_, err := h.e.Probe(ctx, f.dir)
		switch {
		case err == nil:
			r.failf("Probe accepted %s as a copy of the engine", f.what)
		case !engine.HasCode(err, engine.CodeNotAnInstall):
			r.failf("Probe refused %s without the code %q: %v", f.what, engine.CodeNotAnInstall, err)
		}
	}

	if h.fx.ProbeDir == "" {
		return
	}
	inst, err := h.e.Probe(ctx, h.fx.ProbeDir)
	if err != nil {
		r.failf("Probe refused the folder of the fixtures: %v", err)
		return
	}
	if inst.Engine != h.e.ID() {
		r.failf("Probe gives an installation of the engine %q, want %q", inst.Engine, h.e.ID())
	}
	if !filepath.IsAbs(inst.Root) {
		r.failf("Probe gives a root that is not an absolute path")
	}
	if !filepath.IsAbs(inst.Executable) {
		r.failf("Probe gives a program that is not an absolute path")
	}
	switch inst.Health {
	case engine.HealthOK:
		if len(inst.Problems) > 0 {
			r.failf("Probe gives a healthy installation with %d problems", len(inst.Problems))
		}
		if inst.Version == "" {
			r.failf("Probe gives a healthy installation with no version")
		}
	case engine.HealthDegraded, engine.HealthBroken:
		if len(inst.Problems) == 0 {
			r.failf("Probe gives the health %q and names no problem", inst.Health)
		}
	default:
		r.failf("Probe gives the unknown health %q", inst.Health)
	}
	for _, p := range inst.Problems {
		if p.Code == "" || strings.TrimSpace(p.Message) == "" {
			r.failf("Probe gives a problem with no code or no message")
		}
	}
	again, err := h.e.Probe(ctx, h.fx.ProbeDir)
	if err != nil || !reflect.DeepEqual(again, inst) {
		r.failf("Probe gives two different answers for the same folder")
	}
}

// checkCapabilities: the adapter reads the capabilities of the fixtures, in
// the one form that makes two reads equal.
func checkCapabilities(h *harness, r *report) {
	ctx := context.Background()
	want := h.fx.Capabilities
	got, err := h.e.Capabilities(ctx, h.fx.Installation)
	if err != nil {
		r.failf("Capabilities gave an error for the installation of the fixtures: %v", err)
		return
	}
	if !sameCapabilities(got, want) {
		r.failf("Capabilities() = %+v, want the capabilities of the fixtures %+v", got, want)
	}
	if !sameCapabilities(got, engine.NewCapabilities(got.Options, got.Features, got.APIs)) {
		r.failf("the lists of Capabilities() are not in order or hold a name twice: build them with engine.NewCapabilities")
	}
	if len(got.Options) == 0 {
		r.failf("Capabilities() names no option that the build accepts")
	}
	if len(got.APIs) == 0 {
		r.failf("Capabilities() names no API that the build speaks")
	}
	for _, api := range got.APIs {
		if api.Path() == "" {
			r.failf("Capabilities() names the unknown API %q", api)
		}
	}
	again, err := h.e.Capabilities(ctx, h.fx.Installation)
	if err != nil || !sameCapabilities(again, got) {
		r.failf("Capabilities gives two different answers for the same installation")
	}
}

func sameCapabilities(a, b engine.Capabilities) bool {
	return slices.Equal(a.Options, b.Options) && slices.Equal(a.Features, b.Features) && slices.Equal(a.APIs, b.APIs)
}
