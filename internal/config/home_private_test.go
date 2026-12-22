package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// fakePrivacy holds the steps of a home folder that another account can
// change. Each step records its calls, so a test sees whether a change ran.
type fakePrivacy struct {
	ops      privacyOps
	protects int
	restores []string
	records  int
	// lists maps a path to its access list, for the walk.
	lists map[string]winsys.AccessList
	// private is what the private step reports.
	private bool
}

// newFakePrivacy returns the fake steps for a home that is open to change and
// owned by the user. The record is the text "fake:" and the name of the
// current rights.
func newFakePrivacy(t *testing.T) *fakePrivacy {
	t.Helper()
	f := &fakePrivacy{lists: map[string]winsys.AccessList{}}
	f.ops = privacyOps{
		admits:       "your account",
		recordPrefix: "fake:",
		link:         func(string) (bool, error) { return false, nil },
		keeps:        func(string) (bool, error) { return true, nil },
		owned:        func(string) (bool, error) { return true, nil },
		profile:      func() (string, error) { return "", errors.New("no profile") },
		openness: func(string) (Openness, error) {
			if f.private {
				return Openness{}, nil
			}
			return Openness{Change: true, Read: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}, nil
		},
		private: func(string) (bool, error) { return f.private, nil },
		protect: func(string) error {
			f.protects++
			return nil
		},
		record: func(string) (string, error) {
			f.records++
			return "fake:before", nil
		},
		restore: func(path, record string) error {
			f.restores = append(f.restores, record)
			return nil
		},
	}
	return f
}

// withWalk gives the fake an access list for the walk: the function that
// reads the list of a path, with the fake lists.
func (f *fakePrivacy) withWalk() {
	f.ops.access = func(path string) (winsys.AccessList, error) {
		if list, ok := f.lists[path]; ok {
			return list, nil
		}
		return winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: []winsys.AccessEntry{{
			Trustee: winsys.TrusteeCurrentUser, Allow: true, FullControl: true,
		}}}, nil
	}
}

// privacyHome makes a temporary home folder with the given top-level entries.
// A name that ends with a slash is a folder.
func privacyHome(t *testing.T, names ...string) Layout {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "/") {
			if err := os.Mkdir(filepath.Join(home, strings.TrimSuffix(name, "/")), 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(filepath.Join(home, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Layout{Home: home}
}

// knownHome is a home with every name that Spork uses, as Ensure makes it.
func knownHome(t *testing.T) Layout {
	return privacyHome(t, "config.toml", "run/", "state/", "recipes/", "engines/", "tools/", "logs/", "cache/", "history/")
}

// noPath fails the test when a message holds the path of the home or a file
// name inside it.
func noPath(t *testing.T, err error, l Layout) {
	t.Helper()
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), l.Home) {
		t.Errorf("the message holds the path of the home: %s", err)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var p Problem
	if !errors.As(err, &p) || p.Code != code {
		t.Fatalf("error = %v, want a Problem with code %s", err, code)
	}
}

func TestHomePrivacyRefusal(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		l := Layout{Home: filepath.Join(t.TempDir(), "missing")}
		f := newFakePrivacy(t)
		f.ops.link = func(path string) (bool, error) {
			return false, &os.PathError{Op: "lstat", Path: path, Err: fs.ErrNotExist}
		}
		err := newHomePrivacy(l, f.ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
		if f.protects != 0 {
			t.Error("protect ran for a refused home")
		}
	})
	t.Run("link", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.link = func(string) (bool, error) { return true, nil }
		err := newHomePrivacy(l, f.ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
		noPath(t, err, l)
	})
	t.Run("root of a volume", func(t *testing.T) {
		// The root of the volume of the temporary folder: its parent is itself.
		root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
		err := newHomePrivacy(Layout{Home: root}, newFakePrivacy(t).ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
	})
	t.Run("the profile is inside the home", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.profile = func() (string, error) { return filepath.Join(l.Home, "user"), nil }
		err := newHomePrivacy(l, f.ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
		noPath(t, err, l)
	})
	t.Run("no access lists", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.keeps = func(string) (bool, error) { return false, nil }
		wantCode(t, newHomePrivacy(l, f.ops).Refusal(), CodeHomeNotChangeable)
	})
	t.Run("another owner", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.owned = func(string) (bool, error) { return false, nil }
		wantCode(t, newHomePrivacy(l, f.ops).Refusal(), CodeHomeNotChangeable)
	})
	t.Run("an unknown name", func(t *testing.T) {
		l := privacyHome(t, "config.toml", "run/", "models/")
		err := newHomePrivacy(l, newFakePrivacy(t).ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
		noPath(t, err, l)
		if strings.Contains(err.Error(), "models") {
			t.Errorf("the message names the unknown folder: %s", err)
		}
	})
	t.Run("a file with a known prefix passes", func(t *testing.T) {
		l := privacyHome(t, "config.toml", "config.toml.tmp-1", ".doctor-42.tmp", "run/", "state/")
		if err := newHomePrivacy(l, newFakePrivacy(t).ops).Refusal(); err != nil {
			t.Errorf("Refusal = %v, want nil", err)
		}
	})
	t.Run("not open to change or read", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.openness = func(string) (Openness, error) { return Openness{}, nil }
		wantCode(t, newHomePrivacy(l, f.ops).Refusal(), CodeHomeNotChangeable)
	})
	t.Run("a system error", func(t *testing.T) {
		l := knownHome(t)
		f := newFakePrivacy(t)
		f.ops.openness = func(path string) (Openness, error) { return Openness{}, errors.New("access denied") }
		err := newHomePrivacy(l, f.ops).Refusal()
		wantCode(t, err, CodeHomeNotChangeable)
		noPath(t, err, l)
	})
	t.Run("an open home with every known name passes", func(t *testing.T) {
		l := knownHome(t)
		if err := newHomePrivacy(l, newFakePrivacy(t).ops).Refusal(); err != nil {
			t.Errorf("Refusal = %v, want nil", err)
		}
	})
}

func TestStaysOpen(t *testing.T) {
	own := func(protected bool, entries ...winsys.AccessEntry) winsys.AccessList {
		return winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: protected, Entries: entries}
	}
	allowOther := winsys.AccessEntry{Trustee: winsys.TrusteeOther, Allow: true, Mask: 0x1F01FF}
	allowOwn := winsys.AccessEntry{Trustee: winsys.TrusteeCurrentUser, Allow: true, FullControl: true}
	creator := winsys.AccessEntry{Trustee: winsys.TrusteeCreatorOwner, Allow: true, FullControl: true}
	tests := []struct {
		name string
		list winsys.AccessList
		want bool
	}{
		{"an inherited entry of others", own(false, withInherited(allowOther)), false},
		{"an own entry for others", own(false, allowOther), true},
		{"an inherited entry of others on a protected list", own(true, withInherited(allowOther)), true},
		{"another owner", winsys.AccessList{Owner: winsys.TrusteeOther, Protected: true, Entries: []winsys.AccessEntry{allowOwn}}, true},
		{"an own entry for CREATOR OWNER", own(true, creator), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := staysOpen(tt.list); got != tt.want {
				t.Errorf("staysOpen = %v, want %v", got, tt.want)
			}
		})
	}
}

// withInherited marks an entry as one that the folder above passes on.
func withInherited(e winsys.AccessEntry) winsys.AccessEntry {
	e.Inherited = true
	return e
}

func TestHomePrivacyCheckCountsWhatStaysOpen(t *testing.T) {
	l := privacyHome(t, "config.toml", "run/", "state/")
	for _, name := range []string{"secret-name.txt", "other-name.txt"} {
		if err := os.WriteFile(filepath.Join(l.StateDir(), name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := newFakePrivacy(t)
	f.withWalk()
	other := winsys.AccessEntry{Trustee: winsys.TrusteeOther, Allow: true, Mask: 0x1F01FF}
	f.lists[filepath.Join(l.StateDir(), "secret-name.txt")] = winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: []winsys.AccessEntry{other}}
	f.lists[filepath.Join(l.StateDir(), "other-name.txt")] = winsys.AccessList{Owner: winsys.TrusteeCurrentUser, Protected: true, Entries: []winsys.AccessEntry{other}}

	err := newHomePrivacy(l, f.ops).Check(context.Background())
	wantCode(t, err, CodeHomeNotChangeable)
	if !strings.Contains(err.Error(), "2 files or folders") {
		t.Errorf("message = %q, want the count of 2", err)
	}
	noPath(t, err, l)
	for _, name := range []string{"secret-name.txt", "other-name.txt"} {
		if strings.Contains(err.Error(), name) {
			t.Errorf("the message names %s", name)
		}
	}

	// A cancelled context returns its error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := newHomePrivacy(l, f.ops).Check(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Check with a cancelled context = %v, want context.Canceled", err)
	}
}

func TestHomePrivacyCheckWithoutListsCountsEngines(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	engines := l.EnginesDir()
	f.ops.openness = func(path string) (Openness, error) {
		if path == engines {
			return Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}}, nil
		}
		return Openness{}, nil
	}
	if err := newHomePrivacy(l, f.ops).Check(context.Background()); err == nil {
		t.Fatal("Check passed with an engines folder that another account can change")
	}
}

func TestMakePrivateRestoresWhenTheChangeFails(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	f.ops.protect = func(string) error { return errors.New("access is denied") }
	err := newHomePrivacy(l, f.ops).MakePrivate(context.Background(), l.Home)
	wantCode(t, err, CodeHomeNotChangeable)
	if len(f.restores) != 1 || f.restores[0] != "fake:before" {
		t.Errorf("restores = %v, want the record once", f.restores)
	}
	if !strings.Contains(err.Error(), "as they were before") {
		t.Errorf("message = %q, want the restored words", err)
	}
	noPath(t, err, l)
}

func TestMakePrivateRestoresWhenTheHomeStaysOpen(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	// protect succeeds but the home stays open.
	f.ops.protect = func(string) error { return nil }
	err := newHomePrivacy(l, f.ops).MakePrivate(context.Background(), l.Home)
	wantCode(t, err, CodeHomeNotChangeable)
	if len(f.restores) != 1 {
		t.Errorf("restores = %v, want one restore", f.restores)
	}
	if !strings.Contains(err.Error(), "still open to another account") {
		t.Errorf("message = %q, want the reason of the open folder", err)
	}
}

func TestMakePrivateSaysWhenTheRestoreFails(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	f.ops.protect = func(string) error { return errors.New("access is denied") }
	f.ops.restore = func(string, string) error { return errors.New("access is denied") }
	err := newHomePrivacy(l, f.ops).MakePrivate(context.Background(), l.Home)
	if !errors.Is(err, ErrHomeNotRestored) {
		t.Fatalf("error = %v, want ErrHomeNotRestored", err)
	}
	noPath(t, err, l)
}

func TestMakePrivateFinishesAfterTheContextEnds(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	f.ops.protect = func(string) error {
		f.private = true
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := newHomePrivacy(l, f.ops).MakePrivate(ctx, l.Home); err != nil {
		t.Fatalf("MakePrivate after the context ended: %v", err)
	}
	if len(f.restores) != 0 {
		t.Errorf("restores = %v, want none", f.restores)
	}
}

func TestHomePrivacyRefusesAnotherFolder(t *testing.T) {
	l := knownHome(t)
	other := filepath.Join(t.TempDir(), "other")
	f := newFakePrivacy(t)
	p := newHomePrivacy(l, f.ops)
	if _, err := p.State(other); err == nil {
		t.Error("State of another folder: no error")
	}
	if _, err := p.Record(other); err == nil {
		t.Error("Record of another folder: no error")
	}
	if err := p.MakePrivate(context.Background(), other); err == nil {
		t.Error("MakePrivate of another folder: no error")
	}
	if err := p.Restore(other, "fake:before"); err == nil {
		t.Error("Restore of another folder: no error")
	}
	if f.protects != 0 || f.records != 0 || len(f.restores) != 0 {
		t.Errorf("a step ran for another folder: protects %d, records %d, restores %d", f.protects, f.records, len(f.restores))
	}

	// A linked home is refused too. The list that State and Restore read is
	// the list of the link, and a restore through it would change the wrong
	// folder.
	f.ops.link = func(string) (bool, error) { return true, nil }
	p = newHomePrivacy(l, f.ops)
	if _, err := p.State(l.Home); err == nil {
		t.Error("State of a linked home: no error")
	}
	if err := p.Restore(l.Home, "fake:before"); err == nil {
		t.Error("Restore of a linked home: no error")
	}
	if len(f.restores) != 0 {
		t.Errorf("restore ran for a linked home: %d calls", len(f.restores))
	}
}

// errListShape is an error of the shape that winsys gives a restore whose list
// differs from the record: a wrapper that names the path, and a reason that
// names no path.
var errListShape = errors.New("the access list differs from the record")

// TestRestoreFailureMessageHoldsNoPath checks that a failed restore, in an undo
// or in a change, never puts the path of the home into its message.
func TestRestoreFailureMessageHoldsNoPath(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	f.ops.restore = func(path, record string) error {
		return fmt.Errorf("restore access list of %q: %w", path, errListShape)
	}
	p := newHomePrivacy(l, f.ops)
	err := p.Restore(l.Home, "fake:before")
	if err == nil {
		t.Fatal("Restore: no error")
	}
	noPath(t, err, l)

	f.ops.protect = func(string) error { return errors.New("access is denied") }
	err = p.MakePrivate(context.Background(), l.Home)
	if !errors.Is(err, ErrHomeNotRestored) {
		t.Fatalf("MakePrivate with a failed restore: error = %v, want ErrHomeNotRestored", err)
	}
	noPath(t, err, l)
}

func TestRestoreRefusesARecordOfAnotherSystem(t *testing.T) {
	l := knownHome(t)
	f := newFakePrivacy(t)
	err := newHomePrivacy(l, f.ops).Restore(l.Home, "sddl:D:")
	if err == nil || !strings.Contains(err.Error(), "from another system") {
		t.Errorf("Restore of another system's record = %v", err)
	}
	if len(f.restores) != 0 {
		t.Error("restore ran for a record of another system")
	}
}
