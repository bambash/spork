package engine

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func TestCheckKey(t *testing.T) {
	good := []string{
		"a", "ctx-size", "n-gpu-layers", "kv-cache-dtype", "top-k", "x2", "cache-reuse-256",
		strings.Repeat("a", MaxKeyLen),
	}
	for _, key := range good {
		if err := CheckKey(key); err != nil {
			t.Errorf("CheckKey(%q) = %v, want no error", key, err)
		}
	}

	bad := []string{
		"",
		"-port",                          // would read as a short flag
		"--port",                         // the dashes are not part of the name
		"port ",                          // a trailing blank
		"ctx size",                       // two arguments
		"ctx=1",                          // a value inside the name
		"Port",                           // a second spelling of a managed name
		"ctx_size",                       // a second spelling of ctx-size
		"a--b",                           // an empty part
		"a-",                             // an empty part at the end
		"9lives",                         // starts with a digit
		"port\n",                         // a control character
		"port\x00",                       // a NUL
		"p\u00f6rt",                      // not ASCII
		"host;rm",                        // a shell character
		"a/b",                            // a path
		"\u202eport",                     // reverses the reading direction
		strings.Repeat("a", MaxKeyLen+1), // too long
	}
	for _, key := range bad {
		err := CheckKey(key)
		if err == nil {
			t.Errorf("CheckKey(%q) accepted the name", key)
			continue
		}
		if CodeOf(err) != CodeOptionKeyInvalid {
			t.Errorf("CheckKey(%q) has the code %q, want %q", key, CodeOf(err), CodeOptionKeyInvalid)
		}
		// The message must be safe to show: no raw control character.
		if strings.ContainsAny(err.Error(), "\n\x00\u202e") {
			t.Errorf("the message for %q holds a raw control character", key)
		}
	}
}

func testRules() OptionRules {
	return OptionRules{
		Managed: []string{"host", "port", "model", "api-key-file"},
		Refused: []string{"api-key", "config"},
		Allowed: []string{
			"alias", "api-key", "config", "ctx-size", "flash-attn", "host", "jinja", "mmap", "no-mmap",
			"port", "seed", "temp", "threads", "warmup",
		},
		Schema: Schema{Settings: []Setting{
			{Key: "ctx-size", Type: TypeInt, Min: Known(256.0)},
			// Off by default.
			{Key: "flash-attn", Type: TypeBool},
			// On by default, with an option that turns it off.
			{Key: "mmap", Type: TypeBool, Default: Bool(true), Off: "no-mmap"},
			// On by default, and the engine has no option that turns it off.
			{Key: "warmup", Type: TypeBool, Default: Bool(true)},
		}},
	}
}

func TestCheckOptionsRefusesAManagedKey(t *testing.T) {
	for _, key := range []string{"host", "port", "model", "api-key-file"} {
		err := CheckOptions(Options{key: String("x")}, testRules())
		if CodeOf(err) != CodeOptionManaged {
			t.Errorf("option %q: code = %q (%v), want %q", key, CodeOf(err), err, CodeOptionManaged)
		}
	}
}

func TestCheckOptionsRefusesAKeyWithUnsafeCharacters(t *testing.T) {
	for _, key := range []string{"-port", "ctx size", "port=1", "Port", "ctx_size", "port\n", "host;rm"} {
		err := CheckOptions(Options{key: Int(1)}, testRules())
		if CodeOf(err) != CodeOptionKeyInvalid {
			t.Errorf("option %q: code = %q (%v), want %q", key, CodeOf(err), err, CodeOptionKeyInvalid)
		}
	}
}

func TestOptionsRefuseANestedValue(t *testing.T) {
	// A recipe arrives as decoded JSON or TOML. A list or a table could
	// become more than one argument, so the conversion refuses it.
	for name, nested := range map[string]any{
		"list":  []any{"1", "--port", "9"},
		"table": map[string]any{"port": 9},
	} {
		_, err := OptionsFrom(map[string]any{"ctx-size": nested})
		if CodeOf(err) != CodeOptionValueInvalid {
			t.Errorf("a %s: code = %q (%v), want %q", name, CodeOf(err), err, CodeOptionValueInvalid)
		}
	}
	// A value that was never set is refused as well.
	err := CheckOptions(Options{"ctx-size": Value{}}, testRules())
	if CodeOf(err) != CodeOptionValueInvalid {
		t.Errorf("an unset value: code = %q (%v), want %q", CodeOf(err), err, CodeOptionValueInvalid)
	}
}

func TestCheckOptions(t *testing.T) {
	tests := []struct {
		name string
		key  string
		v    Value
		want Code // empty when the option passes
	}{
		{"number in the schema", "ctx-size", Int(4096), ""},
		{"switch that is off by default, on", "flash-attn", Bool(true), ""},
		{"switch that is off by default, off", "flash-attn", Bool(false), ""},
		{"switch with an option that turns it off, on", "mmap", Bool(true), ""},
		{"switch with an option that turns it off, off", "mmap", Bool(false), ""},
		{"switch that is on by default, on", "warmup", Bool(true), ""},
		{"switch outside the schema, on", "jinja", Bool(true), ""},
		{"the option that turns a switch off, on", "no-mmap", Bool(true), ""},
		{"allowed option outside the schema", "threads", Int(8), ""},
		{"negative number", "seed", Int(-1), ""},
		{"fraction", "temp", Float(0.7), ""},
		{"text", "alias", String("mirepoix 9b"), ""},
		{"text with marks", "alias", String("a=b,c:d/e"), ""},
		{"empty text", "alias", String(""), ""},

		{"refused key", "config", String("x.yaml"), CodeOptionRefused},
		{"key on the command line", "api-key", String("x"), CodeOptionRefused},
		{"option the build does not have", "no-such-option", Int(1), CodeOptionUnknown},
		{"short form of a managed key", "p", Int(1), CodeOptionUnknown},

		// Nothing that Spork can write turns these off.
		{"switch that is on by default and cannot be turned off, off", "warmup", Bool(false), CodeOptionValueInvalid},
		{"switch outside the schema, off", "jinja", Bool(false), CodeOptionValueInvalid},
		{"the option that turns a switch off, off", "no-mmap", Bool(false), CodeOptionValueInvalid},

		{"wrong type for the schema", "ctx-size", String("big"), CodeOptionValueInvalid},
		{"below the limit of the schema", "ctx-size", Int(8), CodeOptionValueInvalid},
		{"number that is not one", "temp", Float(math.NaN()), CodeOptionValueInvalid},
		{"number without end", "temp", Float(math.Inf(-1)), CodeOptionValueInvalid},
		{"text that starts with a dash", "alias", String("--port"), CodeOptionValueInvalid},
		{"negative number as text", "alias", String("-1"), CodeOptionValueInvalid},
		{"line feed", "alias", String("a\n--port 9"), CodeOptionValueInvalid},
		{"NUL", "alias", String("a\x00b"), CodeOptionValueInvalid},
		{"tab", "alias", String("a\tb"), CodeOptionValueInvalid},
		{"escape", "alias", String("a\x1b[2Jb"), CodeOptionValueInvalid},
		{"reversed reading direction", "alias", String("a\u202eb"), CodeOptionValueInvalid},
		{"zero-width character", "alias", String("a\u200bb"), CodeOptionValueInvalid},
		{"line separator", "alias", String("a\u2028b"), CodeOptionValueInvalid},
		{"text that is not UTF-8", "alias", String("a\xffb"), CodeOptionValueInvalid},
		{"text that is too long", "alias", String(strings.Repeat("a", MaxValueLen+1)), CodeOptionValueInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckOptions(Options{tt.key: tt.v}, testRules())
			if got := CodeOf(err); got != tt.want {
				t.Fatalf("code = %q (%v), want %q", got, err, tt.want)
			}
			if err == nil {
				return
			}
			if all := Errors(err); len(all) != 1 || all[0].Key != tt.key {
				t.Errorf("errors = %v, want one error that names %q", all, tt.key)
			}
			if len(err.Error()) > 400 {
				t.Errorf("the message has %d bytes: it must not repeat a long value", len(err.Error()))
			}
		})
	}
}

// A switch and the option that turns it off say one thing twice, or two
// things at once. Both flags would be on the command line, and the engine
// would choose between them.
func TestCheckOptionsRefusesASwitchTogetherWithItsOffOption(t *testing.T) {
	tests := []struct {
		name    string
		on, off Value
		// The keys of the errors, in order.
		want []string
	}{
		{"both true", Bool(true), Bool(true), []string{"mmap"}},
		{"the switch off and the other option on", Bool(false), Bool(true), []string{"mmap"}},
		// A "false" for the option that turns a switch off is refused for
		// its own reason as well.
		{"the switch on and the other option off", Bool(true), Bool(false), []string{"mmap", "no-mmap"}},
		{"both false", Bool(false), Bool(false), []string{"mmap", "no-mmap"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckOptions(Options{"ctx-size": Int(4096), "mmap": tt.on, "no-mmap": tt.off}, testRules())
			all := Errors(err)
			keys := make([]string, len(all))
			for i, e := range all {
				keys[i] = e.Key
				if e.Code != CodeOptionValueInvalid {
					t.Errorf("the error for %q has the code %q, want %q", e.Key, e.Code, CodeOptionValueInvalid)
				}
			}
			if !slices.Equal(keys, tt.want) {
				t.Fatalf("errors for the keys %q (%v), want %q", keys, err, tt.want)
			}
			// The first error is the one for the pair. It names both keys.
			if msg := all[0].Message; !strings.Contains(msg, `"mmap"`) || !strings.Contains(msg, `"no-mmap"`) {
				t.Errorf("the message does not name both options: %s", msg)
			}
		})
	}

	// Each of the two alone passes, and so does the off option of one switch
	// beside another switch.
	for name, options := range map[string]Options{
		"the switch alone":                {"mmap": Bool(false)},
		"the off option alone":            {"no-mmap": Bool(true)},
		"the off option and other switch": {"no-mmap": Bool(true), "flash-attn": Bool(true), "warmup": Bool(true), "jinja": Bool(true)},
	} {
		if err := CheckOptions(options, testRules()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The pair is a pair only where the schema says so.
	rules := testRules()
	rules.Schema = Schema{}
	if err := CheckOptions(Options{"mmap": Bool(true), "no-mmap": Bool(true)}, rules); err != nil {
		t.Errorf("two switches that the schema does not pair: %v", err)
	}
}

func TestCheckOptionsReportsEveryProblemInKeyOrder(t *testing.T) {
	err := CheckOptions(Options{
		"port":     Int(9),
		"ctx-size": Int(4096),
		"config":   String("x"),
		"Bad Key":  Int(1),
		"zzz":      Int(1),
	}, testRules())
	all := Errors(err)
	want := []struct {
		key  string
		code Code
	}{
		{"Bad Key", CodeOptionKeyInvalid},
		{"config", CodeOptionRefused},
		{"port", CodeOptionManaged},
		{"zzz", CodeOptionUnknown},
	}
	if len(all) != len(want) {
		t.Fatalf("got %d errors, want %d: %v", len(all), len(want), err)
	}
	for i, w := range want {
		if all[i].Key != w.key || all[i].Code != w.code {
			t.Errorf("error %d = %q %q, want %q %q", i, all[i].Key, all[i].Code, w.key, w.code)
		}
	}
	if err := CheckOptions(nil, testRules()); err != nil {
		t.Errorf("no options gave %v", err)
	}
}

func TestOptionArgs(t *testing.T) {
	got := OptionArgs(Options{
		"threads":    Int(8),
		"flash-attn": Bool(true),
		"jinja":      Bool(true),
		"temp":       Float(0.7),
		"alias":      String("mirepoix 9b"),
		"seed":       Int(-1),
		"big":        Float(1e21),
		"unset":      {},
	}, testRules().Schema)
	want := []string{
		"--alias", "mirepoix 9b",
		"--big", "1000000000000000000000",
		"--flash-attn",
		"--jinja",
		"--seed", "-1",
		"--temp", "0.7",
		"--threads", "8",
	}
	if !slices.Equal(got, want) {
		t.Errorf("OptionArgs = %q\nwant        %q", got, want)
	}
	if OptionArgs(nil, testRules().Schema) != nil || OptionArgs(nil, Schema{}) != nil {
		t.Error("no options must give no arguments")
	}
}

func TestOptionArgsOfSwitches(t *testing.T) {
	schema := testRules().Schema
	tests := []struct {
		name    string
		options Options
		want    []string
	}{
		{"on", Options{"mmap": Bool(true)}, []string{"--mmap"}},
		// The engine has the switch on by default, so "off" must be written.
		{"off, with an option that turns it off", Options{"mmap": Bool(false)}, []string{"--no-mmap"}},
		{"off by default, on", Options{"flash-attn": Bool(true)}, []string{"--flash-attn"}},
		// The engine has the switch off by default, so leaving it out is right.
		{"off by default, off", Options{"flash-attn": Bool(false)}, nil},
		{"on by default, on", Options{"warmup": Bool(true)}, []string{"--warmup"}},
		// The option that turns a switch off stands where the switch stands in
		// key order.
		{"in key order", Options{"alias": String("x"), "mmap": Bool(false), "threads": Int(8)},
			[]string{"--alias", "x", "--no-mmap", "--threads", "8"}},
		{"a switch outside the schema, on", Options{"jinja": Bool(true)}, []string{"--jinja"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckOptions(tt.options, testRules()); err != nil {
				t.Fatalf("CheckOptions refused the options: %v", err)
			}
			if got := OptionArgs(tt.options, schema); !slices.Equal(got, tt.want) {
				t.Errorf("OptionArgs = %q, want %q", got, tt.want)
			}
		})
	}

	// A "false" that cannot be written never reaches OptionArgs: the check
	// refuses it. Without the check it would change nothing in the engine.
	for _, key := range []string{"warmup", "jinja"} {
		options := Options{key: Bool(false)}
		if CodeOf(CheckOptions(options, testRules())) != CodeOptionValueInvalid {
			t.Errorf("CheckOptions accepted %s = false", key)
		}
		if got := OptionArgs(options, schema); got != nil {
			t.Errorf("OptionArgs wrote %q for %s = false", got, key)
		}
	}
}

func TestOptionArgsAreStable(t *testing.T) {
	options := Options{}
	for _, key := range []string{"k", "c", "x", "a", "m", "e", "t", "b", "z", "d"} {
		options[key] = String(key)
	}
	first := OptionArgs(options, Schema{})
	for range 50 {
		if !slices.Equal(OptionArgs(options, Schema{}), first) {
			t.Fatal("the same options gave two different argument lists")
		}
	}
	if !slices.IsSortedFunc(first, func(a, b string) int {
		return strings.Compare(strings.TrimPrefix(a, "--"), strings.TrimPrefix(b, "--"))
	}) {
		t.Errorf("the arguments are not in key order: %q", first)
	}
}

func TestArgsPutsManagedArgumentsLast(t *testing.T) {
	head := []string{"serve", "--model", "pack"}
	managed := []string{"--host", "127.0.0.1", "--port", "49152"}
	got := Args(head, Options{"threads": Int(8), "alias": String("x"), "mmap": Bool(false)}, testRules().Schema, managed)
	want := []string{"serve", "--model", "pack", "--alias", "x", "--no-mmap", "--threads", "8", "--host", "127.0.0.1", "--port", "49152"}
	if !slices.Equal(got, want) {
		t.Errorf("Args = %q\nwant  %q", got, want)
	}
	if !slices.Equal(got[len(got)-len(managed):], managed) {
		t.Error("the managed arguments are not the last ones")
	}

	// The result shares nothing with the head, so a later append cannot
	// change the arguments of another plan.
	roomy := make([]string, 1, 16)
	roomy[0] = "serve"
	a := Args(roomy, nil, Schema{}, []string{"--port", "1"})
	b := Args(roomy, nil, Schema{}, []string{"--port", "2"})
	if a[2] != "1" || b[2] != "2" {
		t.Errorf("two argument lists share memory: %q and %q", a, b)
	}
}
