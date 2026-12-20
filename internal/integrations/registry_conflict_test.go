package integrations

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestCodexFileThatDefinesTheTableInAnotherFormIsSetByHand checks the tool
// level: the state is manual, the preview refuses, and nothing is written.
func TestCodexFileThatDefinesTheTableInAnotherFormIsSetByHand(t *testing.T) {
	e := newTestEnv(t)
	dir := filepath.Join(e.home, ".codex")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "model = \"example-remote-model\"\n\n[model_providers.spork]\nname = \"a\"\n\n[model_providers.spork]\nname = \"b\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, e.home)

	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var state apitypes.IntegrationState
	for _, in := range list.Integrations {
		if in.ID == "codex" {
			state = in.State
		}
	}
	if state != apitypes.IntegrationManual {
		t.Fatalf("codex state = %q, want manual", state)
	}
	if _, err := e.svc.Preview(context.Background(), "codex"); err == nil {
		t.Fatal("preview of a file in another form gave no error")
	}
	if after := snapshot(t, e.home); !reflect.DeepEqual(before, after) {
		t.Errorf("the file changed:\nbefore %v\nafter %v", before, after)
	}
}
