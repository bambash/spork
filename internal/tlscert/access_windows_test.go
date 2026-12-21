//go:build windows

package tlscert

import (
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

func TestTheKeyFilesAreOwnerOnly(t *testing.T) {
	files := testFiles(t)
	openAt(t, files, &clock{t: t0}, &machine{})
	for _, path := range []string{files.CAKey, files.Key} {
		list, err := winsys.Access(path)
		if err != nil {
			t.Fatalf("Access: %v", err)
		}
		if !list.OwnerOnly() {
			t.Errorf("%s is not owner only", path)
		}
	}
}
