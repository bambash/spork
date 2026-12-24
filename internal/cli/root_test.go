package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/version"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersion(t *testing.T) {
	// The version command asks a daemon in the home. The home is a temporary
	// folder, so no test reaches a daemon of the machine.
	configHome(t)
	code, out, errOut := run(t, "version")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.HasPrefix(out, "spork "+version.Version) {
		t.Errorf("output = %q, want it to start with the version", out)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want none without a daemon that knows of a newer release", errOut)
	}
}

func TestVersionJSON(t *testing.T) {
	configHome(t)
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

// TestHelpListsTheDownloadCommands checks that the commands of the downloads and
// of the list of models are registered: the top help and the help of models
// name them.
func TestHelpListsTheDownloadCommands(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		words []string
	}{
		{name: "the top help", args: []string{"--help"}, words: []string{"\n  pull ", "\n  downloads "}},
		{name: "the help of models", args: []string{"models", "--help"}, words: []string{"\n  list "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := run(t, tc.args...)
			if code != ExitOK {
				t.Fatalf("exit code = %d, want %d", code, ExitOK)
			}
			for _, w := range tc.words {
				if !strings.Contains(out, w) {
					t.Errorf("help lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

// TestHelpListsTheRecipesCommands checks that spork recipes is a command of the
// program, and that its help names each of its subcommands.
func TestHelpListsTheRecipesCommands(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		words []string
	}{
		{name: "the top help", args: []string{"--help"}, words: []string{"\n  recipes "}},
		{name: "the help of recipes", args: []string{"recipes", "--help"},
			words: []string{"\n  list ", "\n  show ", "\n  set ", "\n  rm "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := run(t, tc.args...)
			if code != ExitOK {
				t.Fatalf("exit code = %d, want %d", code, ExitOK)
			}
			for _, w := range tc.words {
				if !strings.Contains(out, w) {
					t.Errorf("help lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

// TestHelpListsTheNotificationsCommands checks that spork notifications is a
// command, with its read and dismiss subcommands.
func TestHelpListsTheNotificationsCommands(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		words []string
	}{
		{name: "the top help", args: []string{"--help"}, words: []string{"\n  notifications "}},
		{name: "the help of notifications", args: []string{"notifications", "--help"},
			words: []string{"\n  read ", "\n  dismiss "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := run(t, tc.args...)
			if code != ExitOK {
				t.Fatalf("exit code = %d, want %d", code, ExitOK)
			}
			for _, w := range tc.words {
				if !strings.Contains(out, w) {
					t.Errorf("help lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

// TestHelpListsTheUsageCommands checks that spork usage is a command of the
// program, and that its help names requests.
func TestHelpListsTheUsageCommands(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		words []string
	}{
		{name: "the top help", args: []string{"--help"}, words: []string{"\n  usage "}},
		{name: "the help of usage", args: []string{"usage", "--help"}, words: []string{"\n  requests "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := run(t, tc.args...)
			if code != ExitOK {
				t.Fatalf("exit code = %d, want %d", code, ExitOK)
			}
			for _, w := range tc.words {
				if !strings.Contains(out, w) {
					t.Errorf("help lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

// TestHelpListsTheEngineCommands checks that spork engines is a command of the
// program, and that its help names each of its subcommands.
func TestHelpListsTheEngineCommands(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		words []string
	}{
		{name: "the top help", args: []string{"--help"}, words: []string{"\n  engines "}},
		{name: "the help of engines", args: []string{"engines", "--help"},
			words: []string{"\n  list ", "\n  install ", "\n  update ", "\n  cancel ", "\n  default ", "\n  check ", "\n  rm "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := run(t, tc.args...)
			if code != ExitOK {
				t.Fatalf("exit code = %d, want %d", code, ExitOK)
			}
			for _, w := range tc.words {
				if !strings.Contains(out, w) {
					t.Errorf("help lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestUnknownFlagIsAUsageError(t *testing.T) {
	configHome(t)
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

// codedError is an error that carries an exit code, as a command returns it
// to end the process with a code of its own.
type codedError struct {
	code    int
	message string
}

func (e codedError) Error() string { return e.message }
func (e codedError) ExitCode() int { return e.code }

func TestExitCodeOf(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantCode   int
		wantOutput string
	}{
		{"no error", nil, ExitOK, ""},
		{"an error", errors.New("the disk is full"), ExitError, "spork: the disk is full\n"},
		{
			"a usage error", usageError{errors.New("unknown flag: --nope")}, ExitUsage,
			"spork: unknown flag: --nope\nRun 'spork --help' for the list of commands.\n",
		},
		// The command has already said what happened.
		{"an exit code with no message", codedError{code: 78}, 78, ""},
		{"an exit code with a message", codedError{code: 3, message: "two checks failed"}, 3, "spork: two checks failed\n"},
		{"a wrapped exit code", fmt.Errorf("run the engine: %w", codedError{code: 134, message: "it crashed"}), 134, "spork: run the engine: it crashed\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var errOut bytes.Buffer
			if got := exitCodeOf(tc.err, &errOut); got != tc.wantCode {
				t.Errorf("exit code = %d, want %d", got, tc.wantCode)
			}
			if errOut.String() != tc.wantOutput {
				t.Errorf("error output = %q, want %q", errOut.String(), tc.wantOutput)
			}
		})
	}
}

// TestLoadRecipeFlagWithoutValueIsAWrongUse runs the flag through the root
// command. A flag with no value is a wrong use, with exit 2, and the flag error
// comes before any request, so nothing starts.
func TestLoadRecipeFlagWithoutValueIsAWrongUse(t *testing.T) {
	t.Setenv("SPORK_HOME", t.TempDir())
	code, _, stderr := run(t, "load", "demo-mirepoix-9b", "--recipe")
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d; stderr %q", code, ExitUsage, stderr)
	}
	if !strings.Contains(stderr, "flag needs an argument") {
		t.Errorf("stderr = %q, want the flag error", stderr)
	}
}

// TestHelpListsTop checks that spork top is a command of the program.
func TestHelpListsTop(t *testing.T) {
	code, out, _ := run(t, "--help")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, "\n  top ") {
		t.Errorf("help lacks top:\n%s", out)
	}
}
