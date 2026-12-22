package llamacpp

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// TestRealCopyArchitectures reads the architecture names of a real copy. The
// name osprey is invented, so the copy must not know it: the answer is known
// and osprey is the only missing name. llama is a real name, which the copy
// holds in its tokenizer, so it is not missing. It runs no program beyond what
// Probe runs.
func TestRealCopyArchitectures(t *testing.T) {
	dir := os.Getenv("SPORK_TEST_LLAMACPP_DIR")
	if dir == "" {
		t.Skip("SPORK_TEST_LLAMACPP_DIR is not set")
	}
	a := New(Deps{})
	ctx := context.Background()
	inst, err := a.Probe(ctx, dir)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	const invented = "osprey"
	missing, known := engine.NewArchitectureReader().Missing(ctx, a, inst, []string{invented, "llama"})
	if !known {
		t.Fatal("the copy gave no answer about an invented architecture")
	}
	if len(missing) != 1 || missing[0] != invented {
		t.Errorf("missing = %v, want [%s]", missing, invented)
	}
}

// TestRealCopy probes a real copy of llama.cpp and reads its option table. It
// runs the program with --version and with --help and with nothing else: no
// model, no server. CI does not set the variable. The test logs no path.
func TestRealCopy(t *testing.T) {
	dir := os.Getenv("SPORK_TEST_LLAMACPP_DIR")
	if dir == "" {
		t.Skip("SPORK_TEST_LLAMACPP_DIR is not set")
	}
	a := New(Deps{})
	inst, err := a.Probe(context.Background(), dir)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	codes := make([]string, 0, len(inst.Problems))
	for _, p := range inst.Problems {
		codes = append(codes, p.Code)
	}
	t.Logf("version %s, channel %s, health %s, problems [%s]", inst.Version, inst.Channel, inst.Health, strings.Join(codes, " "))
	if inst.Health == engine.HealthBroken {
		t.Fatalf("the copy is broken: %v", codes)
	}
	s, err := a.Survey(context.Background(), inst)
	if err != nil {
		t.Fatalf("Survey: %v", err)
	}
	t.Logf("options: schema %d, free %d, managed %d, refused %d, closed %d; unsorted %d; skipped lines %d; offered names %d; features %v",
		s.Options[ClassSchema], s.Options[ClassFree], s.Options[ClassManaged], s.Options[ClassRefused], s.Options[ClassClosed],
		s.UnsortedOptions, s.Skipped, len(s.Capabilities.Options), s.Capabilities.Features)
	if len(s.Unsorted) > 0 {
		t.Logf("spellings that no release has sorted: %s", strings.Join(s.Unsorted, " "))
	}
}
