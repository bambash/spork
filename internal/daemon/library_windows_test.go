//go:build windows

package daemon

import (
	"maps"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestUnlistedJunction checks that a junction in a model folder is named as a
// redirect. The test makes the junction with mklink, which needs no privilege.
func TestUnlistedJunction(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(root, "junction-repo")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("this system does not let the test make a junction: %v: %s", err, out)
	}
	l := restedLibrary([]string{root}, testLogger(&syncBuffer{}))
	want := map[string]apitypes.UnlistedReason{"junction-repo": apitypes.UnlistedRedirect}
	if got := unlistedByName(t, l, root); !maps.Equal(got, want) {
		t.Errorf("unlisted = %v, want %v", got, want)
	}
}
