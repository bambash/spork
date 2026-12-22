//go:build !windows

package winsys

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEveryAccessListCallIsUnsupported(t *testing.T) {
	folder := t.TempDir()
	calls := map[string]func() error{
		"MkdirOwnerOnly": func() error { return MkdirOwnerOnly(filepath.Join(folder, "private")) },
		"CreateOwnerOnly": func() error {
			file, err := CreateOwnerOnly(filepath.Join(folder, "secret"))
			if file != nil {
				file.Close()
				return errors.New("the stub returned a file")
			}
			return err
		},
		"ProtectOwnerOnly": func() error { return ProtectOwnerOnly(folder) },
		"Access":           func() error { _, err := Access(folder); return err },
		"KeepsAccessLists": func() error { _, err := KeepsAccessLists(folder); return err },
		"IsReparsePoint":   func() error { _, err := IsReparsePoint(folder); return err },
		"AccessText":       func() error { _, err := AccessText(folder); return err },
		"RestoreAccess":    func() error { return RestoreAccess(folder, "D:P") },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: error = %v, want ErrUnsupported", name, err)
		}
	}

	// A stub does nothing: it creates no folder and no file.
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the stubs left %d entries in the folder, want none", len(entries))
	}
	if list, _ := Access(folder); list.Protected || len(list.Entries) != 0 || list.OwnerOnly() {
		t.Errorf("Access gave the list %+v with its error, want the empty list", list)
	}
}
