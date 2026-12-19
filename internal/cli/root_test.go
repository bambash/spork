package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"spork/internal/version"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := run(t, "version")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.HasPrefix(out, "spork "+version.Version) {
		t.Errorf("output = %q, want it to start with the version", out)
	}
}

func TestVersionJSON(t *testing.T) {
	code, out, _ := run(t, "version", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	var info version.Info
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if info.Version != version.Version {
		t.Errorf("version = %q, want %q", info.Version, version.Version)
	}
}

func TestNoArgumentsPrintsHelp(t *testing.T) {
	code, out, _ := run(t)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, "Available Commands") {
		t.Errorf("output does not list the commands:\n%s", out)
	}
}

func TestUnknownFlagIsAUsageError(t *testing.T) {
	code, _, errOut := run(t, "version", "--nope")
	if code != ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errOut, "spork --help") {
		t.Errorf("error output does not point at the help:\n%s", errOut)
	}
}

func TestUnknownCommandFails(t *testing.T) {
	code, _, errOut := run(t, "nope")
	if code == ExitOK {
		t.Fatal("an unknown command returned success")
	}
	if !strings.Contains(errOut, "nope") {
		t.Errorf("error output does not name the command:\n%s", errOut)
	}
}
