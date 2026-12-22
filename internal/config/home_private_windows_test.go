package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// windowsHome makes a home folder with every known name inside the temporary
// folder of the hardware tests.
func windowsHome(t *testing.T) Layout {
	t.Helper()
	dir := needAccessLists(t)
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	l := Layout{Home: home}
	for _, sub := range []string{l.RunDir(), l.StateDir(), l.RecipesDir(), l.EnginesDir(), l.ToolsDir(), l.LogsDir(), l.CacheDir(), l.HistoryDir()} {
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// TestHomePrivateAndBackOnWindows makes an open home private, checks that
// Spork then starts from it, and puts the list back exactly.
func TestHomePrivateAndBackOnWindows(t *testing.T) {
	l := windowsHome(t)
	setUsersEntryOn(t, l.Home, 0x001F01FF)
	before := accessOf(t, l.Home)

	p := NewHomePrivacy(l)
	if err := p.Check(context.Background()); err != nil {
		t.Fatalf("Check of an open home that holds known names only: %v", err)
	}
	record, err := p.Record(l.Home)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := p.MakePrivate(context.Background(), l.Home); err != nil {
		t.Fatalf("MakePrivate: %v", err)
	}
	access, err := CheckHomeAccess(l)
	if err != nil {
		t.Fatalf("CheckHomeAccess: %v", err)
	}
	if access.Folders[0].Open.Change || access.Folders[0].Open.Read {
		t.Errorf("the home is open after MakePrivate: %+v", access.Folders[0].Open)
	}
	if err := l.Ensure(); err != nil {
		t.Errorf("Ensure of the private home: %v", err)
	}
	if err := p.Restore(l.Home, record); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if after := accessOf(t, l.Home); !reflect.DeepEqual(after, before) {
		t.Errorf("list after the restore = %s, want %s", fmt.Sprintf("%+v", after), fmt.Sprintf("%+v", before))
	}
	// The record of the restored folder is the record of before. It is never printed.
	if again, err := p.Record(l.Home); err != nil || again != record {
		t.Error("the record after the restore differs from the record before the change")
	}
}

// TestHomePrivateRefusesAJunction makes sure that a junction as the home is
// refused and that the target keeps its list.
func TestHomePrivateRefusesAJunction(t *testing.T) {
	dir := needAccessLists(t)
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	setUsersEntryOn(t, target, 0x001F01FF)
	before := accessOf(t, target)
	link := filepath.Join(dir, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("mklink /J: %v: %s", err, out)
	}
	p := NewHomePrivacy(Layout{Home: link})
	if err := p.MakePrivate(context.Background(), link); err == nil {
		t.Fatal("MakePrivate of a junction: no error")
	}
	if after := accessOf(t, target); !reflect.DeepEqual(after, before) {
		t.Errorf("the target of the junction changed: %s", fmt.Sprintf("%+v", after))
	}
}

// TestHomePrivateRefusesAFileWithItsOwnEntry makes sure that a file inside
// with its own entry for another account stops the fix, and that nothing
// changes.
func TestHomePrivateRefusesAFileWithItsOwnEntry(t *testing.T) {
	l := windowsHome(t)
	inside := filepath.Join(l.StateDir(), "own.txt")
	if err := os.WriteFile(inside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	setUsersEntryOn(t, inside, 0x001F01FF)
	before := accessOf(t, l.Home)

	if err := NewHomePrivacy(l).Check(context.Background()); err == nil {
		t.Fatal("Check passed with a file that another account can open")
	}
	if after := accessOf(t, l.Home); !reflect.DeepEqual(after, before) {
		t.Errorf("the home changed after a refusal: %s", fmt.Sprintf("%+v", after))
	}
}
