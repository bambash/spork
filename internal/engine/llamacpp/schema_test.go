package llamacpp

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestSchemaMatchesTheSorting(t *testing.T) {
	a := New(Deps{})
	var keys []string
	for _, st := range settings() {
		keys = append(keys, st.Key)
	}
	var want []string
	want = append(want, a.sorting.Names(ClassSchema)...)
	want = append(want, SettingExpertCacheReserve)
	slices.Sort(keys)
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("settings %v\nschema class + reserve %v", keys, want)
	}
	for _, dir := range recordedBuilds() {
		schema := a.Schema(capsFor(t, dir))
		if len(schema.Settings) != 27 {
			t.Errorf("%s: %d settings, want 27", dir, len(schema.Settings))
		}
	}
}

func TestSchemaIsSound(t *testing.T) {
	a := New(Deps{})
	managed, refused := a.ManagedKeys(), a.RefusedKeys()
	for _, dir := range recordedBuilds() {
		caps := capsFor(t, dir)
		schema := a.Schema(caps)
		for _, st := range schema.Settings {
			if !caps.HasOption(st.Key) {
				t.Errorf("%s: %q is not an option of the build", dir, st.Key)
			}
			if slices.Contains(managed, st.Key) || slices.Contains(refused, st.Key) {
				t.Errorf("%s: %q is managed or refused", dir, st.Key)
			}
			if c, _ := a.sorting.Of(st.Key); st.Key != SettingExpertCacheReserve && c != ClassSchema {
				t.Errorf("%s: %q has the class %q", dir, st.Key, c)
			}
			if st.Off != "" {
				if c, _ := a.sorting.Of(st.Off); c != ClassFree || !caps.HasOption(st.Off) {
					t.Errorf("%s: the option %q that turns %q off has the class %q or is not offered", dir, st.Off, st.Key, c)
				}
			}
			if !strings.HasSuffix(st.Help, ".") || len(st.Help) > 200 {
				t.Errorf("%s: help of %q is not a short sentence: %q", dir, st.Key, st.Help)
			}
			if st.Type == engine.TypeBool && st.Default.IsZero() == false {
				if on, _ := st.Default.AsBool(); on && st.Off == "" {
					t.Errorf("%s: %q is on by default and nothing turns it off", dir, st.Key)
				}
			}
		}
		if !reflect.DeepEqual(a.Schema(caps), schema) {
			t.Errorf("%s: two schemas for one set of capabilities", dir)
		}
	}
	if got := a.Schema(engine.Capabilities{}); len(got.Settings) != 0 {
		t.Errorf("a build with no option has %d settings", len(got.Settings))
	}
}

// A setting is there only when the build prints its option, and a switch that
// is on by default only when the build prints the option that turns it off.
func TestSchemaFollowsTheBuild(t *testing.T) {
	a := New(Deps{})
	caps := engine.NewCapabilities([]string{"ctx-size", "jinja"}, nil, nil)
	schema := a.Schema(caps)
	if _, ok := schema.Lookup("ctx-size"); !ok {
		t.Errorf("ctx-size is missing")
	}
	if _, ok := schema.Lookup("jinja"); ok {
		t.Errorf("jinja is offered without no-jinja")
	}
	if _, ok := schema.Lookup("temp"); ok {
		t.Errorf("temp is offered without the option")
	}
}

// The defaults of the schema are the defaults that the recorded builds print.
func TestSchemaDefaultsAgreeWithTheHelp(t *testing.T) {
	wants := map[string]string{
		"ctx-size": "default: 0", "parallel": "default: -1", "flash-attn": "default: 'auto'", "temp": "default: 0.80",
		"top-p": "default: 0.95", "top-k": "default: 40", "min-p": "default: 0.05", "load-mode": "default: auto",
		"lazy-mode": "default: auto", "batch-size": "default: 2048", "threads": "default: -1", "cache-type-k": "default: f16",
		"cache-type-v": "default: f16", "kv-offload": "default: enabled", "cache-prompt": "default: enabled",
		"cache-reuse": "default: 0", "repeat-penalty": "default: 1.00", "reasoning-budget": "default: -1",
		"jinja": "default: enabled", "reasoning": "'auto' (detect from template)",
	}
	for _, dir := range recordedBuilds() {
		text := recordedHelp(t, dir)
		for _, st := range settings() {
			want, ok := wants[st.Key]
			if !ok {
				if !st.Default.IsZero() {
					t.Errorf("%s: the default of %q is not checked", dir, st.Key)
				}
				continue
			}
			if st.Default.IsZero() {
				t.Errorf("%s: %q has no default", dir, st.Key)
			}
			entry := entryOf(text, st.Key)
			if !strings.Contains(entry, want) {
				t.Errorf("%s: the entry of --%s does not hold %q:\n%s", dir, st.Key, want, entry)
			}
		}
	}
}

// entryOf returns the lines of the entry of one option in a help text.
func entryOf(text, long string) string {
	var out []string
	in := false
	for line := range strings.SplitSeq(text, "\n") {
		if line != "" && line[0] == '-' {
			in = false
			for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' }) {
				if field == "--"+long {
					in = true
				}
			}
		}
		if in {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
