package cli

import (
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/gateway"
)

// keysHome points the command line at a temporary home and returns it.
func keysHome(t *testing.T) string {
	t.Helper()
	home := configtest.Home(t)
	t.Setenv(config.EnvHome, home)
	return home
}

// storeIn opens the key store of a home, as the daemon does.
func storeIn(home string) *gateway.Keys {
	return gateway.NewKeys(gateway.KeysOptions{Dir: config.Layout{Home: home}.StateDir()})
}

func TestKeysCreateListRevoke(t *testing.T) {
	home := keysHome(t)

	code, out, _ := run(t, "keys", "list")
	if code != ExitOK || !strings.Contains(out, "No API key exists") {
		t.Fatalf("keys list with no key: exit %d, out %q", code, out)
	}

	code, out, errOut := run(t, "keys", "create", "ci-runner", "--scope", "inference+models")
	if code != ExitOK {
		t.Fatalf("keys create: exit %d, stderr %q", code, errOut)
	}
	value := strings.TrimSpace(out)
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(value, gateway.KeyPrefix) {
		t.Fatalf("stdout = %q, want the value alone on one line", out)
	}
	if !strings.Contains(errOut, "does not show it again") || strings.Contains(errOut, value) {
		t.Fatalf("stderr = %q, want the notice and not the value", errOut)
	}

	list, err := storeIn(home).List()
	if err != nil || len(list) != 1 {
		t.Fatalf("store = %+v, %v; want one key", list, err)
	}
	id := list[0].ID

	code, out, _ = run(t, "keys", "list")
	if code != ExitOK || !strings.Contains(out, id) || !strings.Contains(out, "ci-runner") ||
		!strings.Contains(out, "inference+models") || !strings.Contains(out, "never") || strings.Contains(out, value) {
		t.Fatalf("keys list = %q", out)
	}

	code, _, errOut = run(t, "keys", "revoke", id)
	if code != ExitOK {
		t.Fatalf("keys revoke: exit %d, stderr %q", code, errOut)
	}
	code, out, _ = run(t, "keys", "list")
	if code != ExitOK || !strings.Contains(out, "No API key exists") {
		t.Fatalf("keys list after the revoke: exit %d, out %q", code, out)
	}
}

func TestKeysRefusesABadNameOrScope(t *testing.T) {
	keysHome(t)
	tests := []struct {
		name string
		args []string
		code string
	}{
		{"an empty name", []string{"keys", "create", ""}, "key_name_invalid"},
		{"a bad scope", []string{"keys", "create", "x", "--scope", "admin"}, "key_scope_invalid"},
		{"an unknown ID", []string{"keys", "revoke", "000000000000"}, "key_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := run(t, tt.args...)
			if code != ExitError || !strings.Contains(errOut, "["+tt.code+"]") {
				t.Fatalf("exit %d, stderr %q; want exit %d and [%s]", code, errOut, ExitError, tt.code)
			}
		})
	}
}

func TestKeysRevokeKeepsTheLastKeyOnTheLAN(t *testing.T) {
	home := keysHome(t)
	layout := config.Layout{Home: home}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Gateway.Host, cfg.Gateway.LAN = "0.0.0.0", true
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}

	if code, _, errOut := run(t, "keys", "create", "ci-runner"); code != ExitOK {
		t.Fatalf("keys create: exit %d, stderr %q", code, errOut)
	}
	list, err := storeIn(home).List()
	if err != nil || len(list) != 1 {
		t.Fatalf("store = %+v, %v; want one key", list, err)
	}
	code, _, errOut := run(t, "keys", "revoke", list[0].ID)
	if code != ExitError || !strings.Contains(errOut, "[key_last_on_lan]") {
		t.Fatalf("revoke of the last key on the LAN: exit %d, stderr %q", code, errOut)
	}
	if n, err := storeIn(home).Count(); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v; want the key kept", n, err)
	}
}

func TestKeysCreateIsSeenByAStoreThatIsOpenAlready(t *testing.T) {
	home := keysHome(t)
	if err := (config.Layout{Home: home}).Ensure(); err != nil {
		t.Fatal(err)
	}
	daemon := storeIn(home)

	code, out, errOut := run(t, "keys", "create", "first")
	if code != ExitOK {
		t.Fatalf("keys create: exit %d, stderr %q", code, errOut)
	}
	first := strings.TrimSpace(out)
	if _, verdict, err := daemon.Check(first); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("the open store does not see the new key: %v, %v", verdict, err)
	}

	list, err := daemon.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if code, _, errOut := run(t, "keys", "create", "second"); code != ExitOK {
		t.Fatalf("second keys create: exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut := run(t, "keys", "revoke", list[0].ID); code != ExitOK {
		t.Fatalf("keys revoke: exit %d, stderr %q", code, errOut)
	}
	if _, verdict, _ := daemon.Check(first); verdict != gateway.KeyRefused {
		t.Fatalf("the open store still accepts the revoked key: %v", verdict)
	}
}
