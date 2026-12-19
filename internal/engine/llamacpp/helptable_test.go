package llamacpp

import (
	"slices"
	"strings"
	"testing"
)

func TestParseRecordedHelp(t *testing.T) {
	tests := []struct {
		dir                       string
		options, longNames, twins int
		only                      []string
		absent                    []string
	}{
		{upstreamDir, 275, 351, 167,
			[]string{"cache-disk", "cache-disk-max-size", "cache-disk-min-tokens", "chat-input-special",
				"kv-unified-preempt", "moe-cache-fit", "service-sock"},
			[]string{"fit-ubatch", "penalize-prompt", "no-penalize-prompt", "spec-draft-adaptive"}},
		{unslothDir, 271, 346, 163,
			[]string{"fit-ubatch", "penalize-prompt", "no-penalize-prompt", "spec-draft-adaptive"},
			[]string{"cache-disk", "moe-cache-fit", "service-sock", "chat-input-special"}},
	}
	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			table := ParseHelp(recordedHelp(t, tt.dir))
			if len(table.Options) != tt.options {
				t.Errorf("options = %d, want %d", len(table.Options), tt.options)
			}
			if got := len(table.LongNames()); got != tt.longNames {
				t.Errorf("long spellings = %d, want %d", got, tt.longNames)
			}
			twins := 0
			for _, o := range table.Options {
				twins += len(o.Env)
			}
			if twins != tt.twins {
				t.Errorf("environment twins = %d, want %d", twins, tt.twins)
			}
			if table.Skipped != 0 {
				t.Errorf("skipped lines = %d, want 0", table.Skipped)
			}
			for _, name := range tt.only {
				if _, ok := table.Lookup(name); !ok {
					t.Errorf("--%s is not in the table", name)
				}
			}
			for _, name := range tt.absent {
				if _, ok := table.Lookup(name); ok {
					t.Errorf("--%s is in the table", name)
				}
			}
		})
	}
}

func TestParseNamedOptions(t *testing.T) {
	table := ParseHelp(recordedHelp(t, upstreamDir))
	tests := []struct {
		long      string
		spellings []string
		value     bool
		env       []string
	}{
		{"threads", []string{"-t", "--threads"}, true, []string{"LLAMA_ARG_THREADS"}},
		{"kv-offload", []string{"-kvo", "--kv-offload", "-nkvo", "--no-kv-offload"}, false, []string{"LLAMA_ARG_KV_OFFLOAD"}},
		{"perf", []string{"--perf", "--no-perf"}, false, []string{"LLAMA_ARG_PERF"}},
		{"predict", []string{"-n", "--predict", "--n-predict"}, true, []string{"LLAMA_ARG_N_PREDICT"}},
		{"flash-attn", []string{"-fa", "--flash-attn"}, true, []string{"LLAMA_ARG_FLASH_ATTN"}},
		{"ui", []string{"--ui", "--webui", "--no-ui", "--no-webui"}, false, []string{"LLAMA_ARG_UI"}},
		{"api-key", []string{"--api-key"}, true, []string{"LLAMA_API_KEY"}},
		{"hf-token", []string{"-hft", "--hf-token"}, true, []string{"HF_TOKEN"}},
		{"mmproj-device", []string{"-mmdev", "--mmproj-device"}, true, []string{"MTMD_BACKEND_DEVICE"}},
		{"cpu-moe", []string{"-cmoe", "--cpu-moe"}, false, []string{"LLAMA_ARG_CPU_MOE"}},
		{"moe-cache-mib", []string{"--moe-cache-mib"}, true, []string{"LLAMA_ARG_MOE_CACHE_MIB"}},
		{"override-tensor", []string{"-ot", "--override-tensor"}, true, []string{"LLAMA_ARG_OVERRIDE_TENSOR"}},
		{"sampling-seq", []string{"--sampler-seq", "--sampling-seq"}, true, nil},
		{"split-mode", []string{"-sm", "--split-mode"}, true, []string{"LLAMA_ARG_SPLIT_MODE"}},
		{"version", []string{"--version"}, false, nil},
		{"help", []string{"-h", "--help", "--usage"}, false, nil},
	}
	for _, tt := range tests {
		o, ok := table.Lookup(tt.long)
		if !ok {
			t.Errorf("--%s is not in the table", tt.long)
			continue
		}
		if !slices.Equal(o.Spellings, tt.spellings) || o.TakesValue() != tt.value || !slices.Equal(o.Env, tt.env) {
			t.Errorf("--%s = %+v, want spellings %v, value %v, env %v", tt.long, o, tt.spellings, tt.value, tt.env)
		}
	}
}

// The twin of an option that Spork refuses is refused in the environment too.
func TestRecordedTwinsAreRefusedInTheEnvironment(t *testing.T) {
	for _, dir := range recordedBuilds() {
		for _, name := range ParseHelp(recordedHelp(t, dir)).EnvNames() {
			if !envRefused(name) {
				t.Errorf("%s: the build reads %s, and a recipe may set it", dir, name)
			}
		}
	}
}

func TestParseInventedTexts(t *testing.T) {
	const text = `----- common params -----

-x,    --extra-one N                    an invented option that takes a value
                                        (env: LLAMA_ARG_EXTRA_ONE)
--extra-two, --no-extra-two             an invented switch with a negated form
-ex,   --extra-three [on|off]           an invented option with an optional value
                                        (env: LLAMA_ARG_EXTRA_THREE, EXTRA_THREE)
--extra-four, --extra_four-alias N      second spelling with an underscore, which is not a spelling
a line of prose that no option owns
--
-1 is not an option either
-q,    --extra-five
                                        a description under the spellings
`
	table := ParseHelp(text)
	var got [][]string
	for _, o := range table.Options {
		got = append(got, o.Spellings)
	}
	want := [][]string{
		{"-x", "--extra-one"}, {"--extra-two", "--no-extra-two"}, {"-ex", "--extra-three"},
		{"--extra-four", "--extra_four-alias"}, {"-q", "--extra-five"},
	}
	// The line with an underscore is a spelling: llama-server accepts both
	// the dash and the underscore. Two lines are not options, and the prose is
	// counted as skipped.
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("spellings = %q, want %q", got, want)
	}
	if table.Skipped != 3 {
		t.Errorf("skipped = %d, want 3", table.Skipped)
	}
	if o, _ := table.Lookup("extra-one"); !o.TakesValue() || !slices.Equal(o.Env, []string{"LLAMA_ARG_EXTRA_ONE"}) {
		t.Errorf("extra-one = %+v", o)
	}
	if o, _ := table.Lookup("extra-two"); o.TakesValue() {
		t.Errorf("extra-two takes a value: %+v", o)
	}
	if o, _ := table.Lookup("extra-three"); !slices.Equal(o.Env, []string{"LLAMA_ARG_EXTRA_THREE", "EXTRA_THREE"}) {
		t.Errorf("extra-three env = %v", o.Env)
	}
	if o, _ := table.Lookup("extra-five"); o.TakesValue() {
		t.Errorf("extra-five takes a value: %+v", o)
	}
}

func TestParseBrokenTexts(t *testing.T) {
	for name, text := range map[string]string{
		"empty":   "",
		"blank":   "\n\n   \n",
		"html":    "<html><body>404</body></html>",
		"binary":  "\x00\x01\x02\xff\xfe",
		"prose":   "usage: a program\nit has no table of options\n",
		"indent":  "    (env: LLAMA_ARG_X)\n    more\n",
		"dashes":  "--\n-\n---\n- -\n",
		"no help": "error: invalid argument: --help\n",
	} {
		t.Run(name, func(t *testing.T) {
			table := ParseHelp(text)
			if len(table.Options) != 0 {
				t.Errorf("options = %v, want none", table.Options)
			}
		})
	}
	// A text that is cut in the middle of an entry keeps what it read.
	cut := ParseHelp("-t,    --threads N                      number of CPU threads\n   ")
	if len(cut.Options) != 1 {
		t.Errorf("cut text gave %d options, want 1", len(cut.Options))
	}
}

func TestParseReadsWindowsLineEnds(t *testing.T) {
	text := strings.ReplaceAll(recordedHelp(t, upstreamDir), "\n", "\r\n")
	table := ParseHelp(text)
	if len(table.Options) != 275 || table.Skipped != 0 {
		t.Errorf("options = %d, skipped = %d, want 275 and 0", len(table.Options), table.Skipped)
	}
	if o, _ := table.Lookup("threads"); !slices.Equal(o.Env, []string{"LLAMA_ARG_THREADS"}) {
		t.Errorf("threads env = %v", o.Env)
	}
}
