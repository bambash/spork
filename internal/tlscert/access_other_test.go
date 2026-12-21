//go:build !windows

package tlscert

import (
	"os"
	"testing"
	"time"
)

func TestTheKeyFilesAreOwnerOnly(t *testing.T) {
	files := testFiles(t)
	openAt(t, files, &clock{t: t0}, &machine{})
	for _, path := range []string{files.CAKey, files.Key} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode of %s = %o, want 600", path, got)
		}
	}
}

func TestAnAuthorityThatOthersCanReadIsReplaced(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	first := openAt(t, files, c, &machine{})
	fp := first.Info().AuthorityFingerprint

	if err := os.Chmod(files.CAKey, 0o644); err != nil {
		t.Fatal(err)
	}
	c.t = t0.Add(time.Minute)
	second := openAt(t, files, c, &machine{})
	if !second.Created() {
		t.Errorf("Created() = false: an authority that others can read was kept")
	}
	if second.Info().AuthorityFingerprint == fp {
		t.Errorf("the authority was not replaced")
	}
}
