//go:build !windows

package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// modeHome makes a home folder with every known name, set to mode. It skips
// the test when the volume of the temporary folder keeps no mode bits.
func modeHome(t *testing.T, mode os.FileMode) Layout {
	t.Helper()
	l := knownHome(t)
	keeps, err := keepsModes(l.Home)
	if err != nil {
		t.Fatalf("keepsModes: %v", err)
	}
	if !keeps {
		t.Skip("the volume of the temporary folder keeps no mode bits")
	}
	if err := os.Chmod(l.Home, mode); err != nil {
		t.Fatal(err)
	}
	return l
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode() & (os.ModePerm | os.ModeSetgid | os.ModeSetuid | os.ModeSticky)
}

func TestHomePrivateAndBackOnAModeSystem(t *testing.T) {
	for _, mode := range []os.FileMode{0o777, 0o775, 0o755, os.ModeSetgid | 0o775} {
		l := modeHome(t, mode)
		inside := filepath.Join(l.RunDir(), "keep.txt")
		if err := os.WriteFile(inside, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := NewHomePrivacy(l)
		if err := p.Check(context.Background()); err != nil {
			t.Fatalf("mode %v: Check: %v", mode, err)
		}
		record, err := p.Record(l.Home)
		if err != nil {
			t.Fatalf("mode %v: Record: %v", mode, err)
		}
		if err := p.MakePrivate(context.Background(), l.Home); err != nil {
			t.Fatalf("mode %v: MakePrivate: %v", mode, err)
		}
		if got := modeOf(t, l.Home); got != os.ModePerm&0o700 {
			t.Errorf("mode %v: after MakePrivate = %v, want 0700", mode, got)
		}
		state, err := p.State(l.Home)
		if err != nil || !state.Private {
			t.Errorf("mode %v: State after MakePrivate = %+v, %v, want private", mode, state, err)
		}
		if err := l.Ensure(); err != nil {
			t.Errorf("mode %v: Ensure of the private home: %v", mode, err)
		}
		if err := p.Restore(l.Home, record); err != nil {
			t.Fatalf("mode %v: Restore: %v", mode, err)
		}
		if got := modeOf(t, l.Home); got != mode&(os.ModePerm|os.ModeSetgid) {
			t.Errorf("mode %v: after Restore = %v", mode, got)
		}
		if got := modeOf(t, inside); got != 0o644 {
			t.Errorf("mode %v: a file inside has mode %v, want 0644", mode, got)
		}
	}
}

func TestHomePrivateRefusesALinkedHome(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o777); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links: %v", err)
	}
	p := NewHomePrivacy(Layout{Home: link})
	if err := p.MakePrivate(context.Background(), link); err == nil {
		t.Fatal("MakePrivate of a link: no error")
	}
	if got := modeOf(t, target); got != 0o777 {
		t.Errorf("the target of the link has mode %v, want 0777", got)
	}
}

func TestHomePrivateRefusesAnOpenEnginesFolder(t *testing.T) {
	l := modeHome(t, 0o700)
	if err := os.Chmod(l.EnginesDir(), 0o777); err != nil {
		t.Fatal(err)
	}
	p := NewHomePrivacy(l)
	if err := p.Check(context.Background()); err == nil {
		t.Fatal("Check passed with an open engines folder")
	}
	if got := modeOf(t, l.Home); got != 0o700 {
		t.Errorf("the home has mode %v after a refusal, want 0700", got)
	}
}

func TestRestoreRefusesABadRecord(t *testing.T) {
	l := modeHome(t, 0o755)
	p := NewHomePrivacy(l)
	for _, record := range []string{"mode:", "mode:9", "mode:17777", "sddl:D:"} {
		if err := p.Restore(l.Home, record); err == nil {
			t.Errorf("Restore(%q): no error", record)
		}
		if got := modeOf(t, l.Home); got != 0o755 {
			t.Fatalf("Restore(%q) changed the mode to %v", record, got)
		}
	}
	if err := p.Restore(l.Home, "mode:"); err != nil && strings.Contains(err.Error(), "mode:") {
		t.Errorf("the error holds the record: %v", err)
	}
}
