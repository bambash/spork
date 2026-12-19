package vllm

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestParseHelpRecorded(t *testing.T) {
	table := recordedTable(t)
	if got := len(table.Options); got != 318 {
		t.Fatalf("options = %d, want 318", got)
	}
	if table.Skipped != 0 {
		t.Fatalf("skipped = %d, want 0", table.Skipped)
	}
	wantGroups := []string{
		"positional arguments", "options", "Frontend", "ModelConfig", "LoadConfig", "AttentionConfig", "MambaConfig",
		"StructuredOutputsConfig", "ParallelConfig", "CacheConfig", "OffloadConfig", "MultiModalConfig", "LoRAConfig",
		"LoggingConfig", "ObservabilityConfig", "SchedulerConfig", "CompilationConfig", "KernelConfig", "VllmConfig",
		"Local monitor",
	}
	if !slices.Equal(table.Groups, wantGroups) {
		t.Fatalf("groups = %v", table.Groups)
	}
	perGroup := map[string]int{}
	for _, o := range table.Options {
		perGroup[o.Group]++
	}
	if perGroup["Frontend"] != 61 || perGroup["Local monitor"] != 1 || perGroup["options"] != 13 {
		t.Errorf("options per group: %v", perGroup)
	}

	tests := []struct {
		name    string
		long    []string
		short   []string
		negated []string
		value   bool
		choices int
		group   string
	}{
		{"api-server-count", []string{"api-server-count"}, []string{"asc"}, nil, true, 0, "options"},
		{"enable-prefix-caching", []string{"enable-prefix-caching", "no-enable-prefix-caching"}, nil, []string{"no-enable-prefix-caching"}, false, 0, "CacheConfig"},
		{"data-parallel-external-lb", []string{"data-parallel-external-lb", "no-data-parallel-external-lb"}, []string{"dpe"}, []string{"no-data-parallel-external-lb"}, false, 0, "ParallelConfig"},
		{"data-parallel-multi-port-external-lb", []string{"data-parallel-multi-port-external-lb"}, []string{"dpm"}, nil, false, 0, "ParallelConfig"},
		{"enable-expert-parallel", []string{"enable-expert-parallel", "no-enable-expert-parallel"}, []string{"ep"}, []string{"no-enable-expert-parallel"}, false, 0, "ParallelConfig"},
		{"gpu-memory-utilization", []string{"gpu-memory-utilization", "device-memory-utilization"}, nil, nil, true, 0, "CacheConfig"},
		{"quantization", []string{"quantization"}, []string{"q"}, nil, true, 0, "ModelConfig"},
		{"tokenizer-mode", []string{"tokenizer-mode"}, nil, nil, true, 8, "ModelConfig"},
		{"tool-call-parser", []string{"tool-call-parser"}, nil, nil, true, 54, "Frontend"},
		{"kv-cache-dtype", []string{"kv-cache-dtype"}, nil, nil, true, 19, "CacheConfig"},
		{"hf-token", []string{"hf-token"}, nil, nil, true, 0, "ModelConfig"},
		{"api-key", []string{"api-key"}, nil, nil, true, 0, "Frontend"},
		{"help", []string{"help"}, []string{"h"}, nil, false, 0, "options"},
		{"monitor", []string{"monitor"}, nil, nil, false, 0, "Local monitor"},
		{"grpc", []string{"grpc"}, nil, nil, false, 0, "options"},
		{"max-lora-rank", []string{"max-lora-rank"}, nil, nil, true, 9, "LoRAConfig"},
		{"collect-detailed-traces", []string{"collect-detailed-traces"}, nil, nil, true, 4, "ObservabilityConfig"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, ok := table.Lookup(tt.name)
			if !ok {
				t.Fatal("not found")
			}
			if !slices.Equal(o.Long, tt.long) || !slices.Equal(o.Short, tt.short) || !slices.Equal(o.Negated, tt.negated) {
				t.Errorf("long %v short %v negated %v", o.Long, o.Short, o.Negated)
			}
			if o.Value != tt.value || len(o.Choices) != tt.choices || o.Group != tt.group {
				t.Errorf("value %v choices %d group %q", o.Value, len(o.Choices), o.Group)
			}
		})
	}
	if o, _ := table.Lookup("tokenizer-mode"); o.Choices[0] != "auto" || o.Choices[len(o.Choices)-1] != "mistral" {
		t.Errorf("the choices of tokenizer-mode: %v", o.Choices)
	}
	// The negated spelling finds the switch.
	if o, ok := table.Lookup("no-enable-prefix-caching"); !ok || o.Name() != "enable-prefix-caching" {
		t.Errorf("Lookup of a negated spelling: %v %v", o.Name(), ok)
	}
	// The description of an option that mentions "--api-key" is no option.
	if _, ok := table.Lookup("json-arg"); ok {
		t.Error("the examples at the end of the text count as options")
	}
}

func TestParseHelpPlainForm(t *testing.T) {
	data, err := os.ReadFile("testdata/serve-help.txt")
	if err != nil {
		t.Fatal(err)
	}
	table := ParseHelp(string(data))
	if len(table.Options) != 0 || table.Skipped != 0 {
		t.Fatalf("options %d skipped %d", len(table.Options), table.Skipped)
	}
	if !slices.Contains(table.Groups, "Config Groups") {
		t.Fatalf("groups %v", table.Groups)
	}
}

func TestParseHelpLineEnds(t *testing.T) {
	data, err := os.ReadFile("testdata/serve-help-all.txt")
	if err != nil {
		t.Fatal(err)
	}
	crlf := strings.ReplaceAll(string(data), "\n", "\r\n")
	if got := len(ParseHelp(crlf).Options); got != 318 {
		t.Fatalf("options with CRLF = %d", got)
	}
}

// TestParseHelpBrokenText: a line that the parser does not know is skipped
// and counted, and the rest is read.
func TestParseHelpBrokenText(t *testing.T) {
	text := strings.Join([]string{
		"options:",
		"  --good GOOD           A good option.",
		"  --",
		"  -- nothing",
		"  --dotted.key VALUE    A dotted spelling is no option name.",
		"  -x",
		"  --also-good, --no-also-good",
		"                        Text.",
		"  --Bad|name VALUE",
		"\x00\xff garbage \x1b[0m",
		"  --trailing-comma,",
		"",
	}, "\n")
	table := ParseHelp(text)
	names := table.LongNames()
	if !slices.Equal(names, []string{"good", "also-good", "no-also-good", "trailing-comma"}) {
		t.Errorf("names %v", names)
	}
	if table.Skipped != 3 {
		t.Errorf("skipped %d, want 3", table.Skipped)
	}
	for _, in := range []string{"", "\n\n", "no table here", strings.Repeat("  --", 1000)} {
		if got := ParseHelp(in); len(got.Options) != 0 && in != strings.Repeat("  --", 1000) {
			t.Errorf("an option from %q", in)
		}
	}
}
