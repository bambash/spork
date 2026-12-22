package gateway_test

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
)

// manualNow is a clock that a test moves.
type manualNow struct {
	mu sync.Mutex
	at time.Time
}

func (m *manualNow) now() time.Time      { m.mu.Lock(); defer m.mu.Unlock(); return m.at }
func (m *manualNow) add(d time.Duration) { m.mu.Lock(); defer m.mu.Unlock(); m.at = m.at.Add(d) }

func newKeysIn(dir string, now func() time.Time) *gateway.Keys {
	return gateway.NewKeys(gateway.KeysOptions{Dir: dir, Now: now, Logger: slog.New(slog.DiscardHandler)})
}

func mustCreate(t *testing.T, k *gateway.Keys, name string, scope gateway.Scope) (gateway.KeyInfo, string) {
	t.Helper()
	info, value, err := k.Create(name, scope)
	if err != nil {
		t.Fatalf("Create(%q): %v", name, err)
	}
	return info, value
}

func keyCode(err error) gateway.Code {
	var ge *gateway.Error
	if errors.As(err, &ge) {
		return ge.Code
	}
	return ""
}

func TestAKeyValueIsShownOnceAndNeverStored(t *testing.T) {
	dir := t.TempDir()
	k := newKeysIn(dir, nil)
	info, value, err := k.Create("ci-runner", gateway.ScopeInferenceModels)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(value, gateway.KeyPrefix) || len(value) != len(gateway.KeyPrefix)+43 {
		t.Fatalf("value %q: want the prefix and 43 characters", value)
	}
	if len(info.ID) != 12 || info.Name != "ci-runner" || info.Scope != gateway.ScopeInferenceModels || info.Created.IsZero() {
		t.Fatalf("info = %+v", info)
	}
	if _, verdict, err := k.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("Check(value) = %v, %v; want KeyMatched", verdict, err)
	}
	for _, name := range []string{"keys.json", "keys-used.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(value)) || bytes.Contains(data, []byte(value[len(gateway.KeyPrefix):])) {
			t.Fatalf("%s holds the value of the key", name)
		}
	}
	list, err := k.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != info.ID {
		t.Fatalf("List = %+v; want the one key", list)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, "keys.json"))
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != 0o600 {
			t.Fatalf("keys.json mode %o, want 600", got)
		}
	}
}

func TestCheckMatchesTheValueOnly(t *testing.T) {
	k := newKeysIn(t.TempDir(), nil)
	if _, verdict, err := k.Check("spork_anything"); err != nil || verdict != gateway.KeyNone {
		t.Fatalf("no key: Check = %v, %v; want KeyNone", verdict, err)
	}
	info, value := mustCreate(t, k, "a", gateway.ScopeInference)
	got, verdict, err := k.Check(value)
	if err != nil || verdict != gateway.KeyMatched || got.ID != info.ID {
		t.Fatalf("Check(value) = %+v, %v, %v; want the key, KeyMatched", got, verdict, err)
	}
	other := newKeysIn(t.TempDir(), nil)
	_, otherValue := mustCreate(t, other, "b", gateway.ScopeInference)
	for _, wrong := range []string{"", value + "x", value[:len(value)-1], otherValue} {
		if _, verdict, err := k.Check(wrong); err != nil || verdict != gateway.KeyRefused {
			t.Errorf("Check(%q) = %v, %v; want KeyRefused", wrong, verdict, err)
		}
	}
}

func TestAChangeByAnotherStoreCountsAtOnce(t *testing.T) {
	dir := t.TempDir()
	daemon := newKeysIn(dir, nil)
	cli := newKeysIn(dir, nil)

	_, value := mustCreate(t, cli, "ci-runner", gateway.ScopeInference)
	if _, verdict, _ := daemon.Check(value); verdict != gateway.KeyMatched {
		t.Fatalf("daemon does not see the key the command line made: %v", verdict)
	}
	list, err := cli.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if _, err := cli.Revoke(list[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, verdict, _ := daemon.Check(value); verdict != gateway.KeyNone {
		t.Fatalf("after the revoke of the last key: verdict %v, want KeyNone", verdict)
	}

	infoA, valueA := mustCreate(t, cli, "a", gateway.ScopeInference)
	_, valueB := mustCreate(t, cli, "b", gateway.ScopeInference)
	if _, verdict, _ := daemon.Check(valueA); verdict != gateway.KeyMatched {
		t.Fatalf("daemon does not see key a: %v", verdict)
	}
	if _, err := cli.Revoke(infoA.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, verdict, _ := daemon.Check(valueA); verdict != gateway.KeyRefused {
		t.Fatalf("revoked key a: verdict %v, want KeyRefused", verdict)
	}
	if _, verdict, _ := daemon.Check(valueB); verdict != gateway.KeyMatched {
		t.Fatalf("key b after a's revoke: verdict %v, want KeyMatched", verdict)
	}
}

func TestTheLastKeyIsKeptOnTheLAN(t *testing.T) {
	k := newKeysIn(t.TempDir(), nil)
	first, _ := mustCreate(t, k, "first", gateway.ScopeInference)
	if _, err := k.Revoke(first.ID, true); keyCode(err) != gateway.CodeKeyLastOnLAN {
		t.Fatalf("revoke of the last key on the LAN: %v, want %s", err, gateway.CodeKeyLastOnLAN)
	}
	if n, err := k.Count(); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v; want 1", n, err)
	}
	second, _ := mustCreate(t, k, "second", gateway.ScopeInference)
	if _, err := k.Revoke(first.ID, true); err != nil {
		t.Fatalf("revoke with another key left: %v", err)
	}
	if _, err := k.Revoke(second.ID, false); err != nil {
		t.Fatalf("revoke off the LAN: %v", err)
	}
	if n, err := k.Count(); err != nil || n != 0 {
		t.Fatalf("Count = %d, %v; want 0", n, err)
	}
	if _, err := k.Revoke("000000000000", false); keyCode(err) != gateway.CodeKeyNotFound {
		t.Fatalf("unknown ID: %v, want %s", err, gateway.CodeKeyNotFound)
	}
}

func TestCreateRefusesABadNameOrScope(t *testing.T) {
	dir := t.TempDir()
	k := newKeysIn(dir, nil)
	refused := []struct {
		name  string
		scope gateway.Scope
		code  gateway.Code
	}{
		{"", gateway.ScopeInference, gateway.CodeKeyNameInvalid},
		{"   ", gateway.ScopeInference, gateway.CodeKeyNameInvalid},
		{strings.Repeat("é", 65), gateway.ScopeInference, gateway.CodeKeyNameInvalid},
		{"tab\there", gateway.ScopeInference, gateway.CodeKeyNameInvalid},
		{"x", "admin", gateway.CodeKeyScopeInvalid},
	}
	for _, tc := range refused {
		if _, _, err := k.Create(tc.name, tc.scope); keyCode(err) != tc.code {
			t.Errorf("Create(%q, %q): %v, want %s", tc.name, tc.scope, err, tc.code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "keys.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused create wrote keys.json: %v", err)
	}
	if _, _, err := k.Create(strings.Repeat("é", 64), gateway.ScopeInference); err != nil {
		t.Fatalf("a name of 64 characters: %v", err)
	}
	info, _, err := k.Create("empty scope", "")
	if err != nil || info.Scope != gateway.ScopeInference {
		t.Fatalf("empty scope: %+v, %v; want ScopeInference", info, err)
	}
}

func TestTheLastUseIsWrittenAtMostOnceAMinute(t *testing.T) {
	dir := t.TempDir()
	clock := &manualNow{at: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
	t0 := clock.now()
	daemon := newKeysIn(dir, clock.now)
	_, value := mustCreate(t, daemon, "ci-runner", gateway.ScopeInference)
	if _, verdict, err := daemon.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("Check at t0: %v, %v", verdict, err)
	}
	lastUsed := func() time.Time {
		list, err := newKeysIn(dir, clock.now).List()
		if err != nil || len(list) != 1 {
			t.Fatalf("List = %+v, %v", list, err)
		}
		return list[0].LastUsed
	}
	if got := lastUsed(); !got.Equal(t0) {
		t.Fatalf("last use after the first check = %v, want %v", got, t0)
	}
	clock.add(30 * time.Second)
	if _, _, err := daemon.Check(value); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(t0) {
		t.Fatalf("a use 30 s later was written: %v, want %v", got, t0)
	}
	clock.add(31 * time.Second)
	if _, _, err := daemon.Check(value); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(t0.Add(61 * time.Second)) {
		t.Fatalf("a use 61 s after the first was not written: %v", got)
	}
}

func TestADamagedKeyFileIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keys.json"), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := newKeysIn(dir, nil)
	if _, verdict, err := k.Check("spork_x"); err == nil || verdict != gateway.KeyRefused {
		t.Fatalf("Check on a damaged file = %v, %v; want an error and KeyRefused", verdict, err)
	}
	if _, err := k.Count(); err == nil {
		t.Fatal("Count on a damaged file gave no error")
	}
}

func TestIsLANHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", false}, {"::1", false}, {"127.0.0.2", false},
		{"0.0.0.0", true}, {"192.0.2.10", true}, {"2001:db8::5", true}, {"::", true},
		{"gateway.example", false}, {"", false},
	}
	for _, tc := range cases {
		if got := gateway.IsLANHost(tc.host); got != tc.want {
			t.Errorf("IsLANHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

// TestTheLastUsesAreKeptWhenTheyCannotBeRead proves that a last-use file which
// cannot be read is not written over, and that the uses made meanwhile join it
// later, the later time of each key winning. A folder in the place of the file
// makes the read fail, as a held file does. The store is opened while the
// folder is there: a store that has read its file does not read it again.
func TestTheLastUsesAreKeptWhenTheyCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	clock := &manualNow{at: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)}
	t0 := clock.now()
	first := newKeysIn(dir, clock.now)
	_, value := mustCreate(t, first, "ci-runner", gateway.ScopeInference)
	if _, verdict, err := first.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("Check at t0: %v, %v", verdict, err)
	}
	used := filepath.Join(dir, "keys-used.json")
	before, err := os.ReadFile(used)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(used); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(used, 0o700); err != nil {
		t.Fatal(err)
	}
	daemon := newKeysIn(dir, clock.now)
	clock.add(61 * time.Second)
	if _, verdict, err := daemon.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("Check while the last-use file cannot be read: %v, %v; want the key to match", verdict, err)
	}
	if info, err := os.Stat(used); err != nil || !info.IsDir() {
		t.Fatalf("the last-use file was replaced while it could not be read: %v", err)
	}

	if err := os.Remove(used); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(used, before, 0o600); err != nil {
		t.Fatal(err)
	}
	clock.add(2 * time.Second)
	list, err := daemon.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if got := list[0].LastUsed; !got.Equal(t0.Add(61 * time.Second)) {
		t.Errorf("last use after the file can be read = %v, want the later use %v", got, t0.Add(61*time.Second))
	}
}
