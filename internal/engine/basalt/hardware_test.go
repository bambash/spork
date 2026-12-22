package basalt

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// hardwareEnv names an install root of a real copy of Basalt. CI does not
// set it. The test runs "basalt --version", "--help" and "serve --help", and
// nothing else: it never starts a server and never loads a model.
const hardwareEnv = "SPORK_TEST_BASALT_DIR"

// TestRealInstallArchitectures reads the architecture names of a real copy. The
// name is invented, so the copy must not know it: the answer is known and the
// name is missing. It runs no program beyond what Probe runs.
func TestRealInstallArchitectures(t *testing.T) {
	dir := os.Getenv(hardwareEnv)
	if dir == "" {
		t.Skipf("%s is not set", hardwareEnv)
	}
	a := New(Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	inst, err := a.Probe(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	const invented = "osprey"
	missing, known := engine.NewArchitectureReader().Missing(ctx, a, inst, []string{invented})
	if !known {
		t.Fatal("the copy gave no answer about an invented architecture")
	}
	if len(missing) != 1 || missing[0] != invented {
		t.Errorf("missing = %v, want [%s]", missing, invented)
	}
}

func TestRealInstall(t *testing.T) {
	dir := os.Getenv(hardwareEnv)
	if dir == "" {
		t.Skipf("%s is not set", hardwareEnv)
	}
	a := New(Options{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	inst, err := a.Probe(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, p := range inst.Problems {
		codes = append(codes, p.Code)
	}
	// The log holds no path.
	t.Logf("version %q, health %q, problems [%s]", inst.Version, inst.Health, strings.Join(codes, " "))
	if inst.Version == "" {
		t.Error("the copy gave no version")
	}

	build, err := a.Inspect(ctx, inst)
	if err != nil {
		t.Fatalf("read the options of the build: %v", err)
	}
	t.Logf("options printed %d, open %d, features %v, unsorted %d %v, skipped lines %d",
		build.Printed, len(build.Capabilities.Options), build.Capabilities.Features, len(build.Unsorted), build.Unsorted, build.Skipped)
	for _, name := range []string{"config", "api-key", "web-port", "mock-engine", "image-dir"} {
		if build.Capabilities.HasOption(name) {
			t.Errorf("the capabilities of the real build hold %q", name)
		}
	}
	schema := a.Schema(build.Capabilities)
	t.Logf("schema settings %d", len(schema.Settings))
	if len(schema.Settings) == 0 {
		t.Error("the schema is empty")
	}
	if !strings.Contains(strings.Join(build.Capabilities.Features, " "), FeatureConfigCheck) {
		t.Logf("this build has no config check")
	}
	if inst.Health == engine.HealthBroken {
		t.Log("the copy is broken, so a plan for it is refused")
	}
}
