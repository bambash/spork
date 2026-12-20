package cli

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
)

// fakeEngineKey is the engine key of the tests. It is not a real key.
const fakeEngineKey = "cli-test-key-not-a-real-one-0123456789"

// fakeEngineLifetime is the maximum lifetime, in seconds, of every engine
// that a test starts. A test takes far less time.
const fakeEngineLifetime = "120"

// fakeEngineKeyFile writes the key of the tests to a file and returns its
// path.
func fakeEngineKeyFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), engine.KeyFileName)
	if err := os.WriteFile(path, []byte(fakeEngineKey), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// syncBuffer collects the output of a command that runs in another
// goroutine.
type syncBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func TestFakeEngineIsHidden(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}} {
		code, out, _ := run(t, args...)
		if code != ExitOK {
			t.Fatalf("spork %v: exit code %d", args, code)
		}
		if strings.Contains(out, fake.Command) {
			t.Errorf("spork %v lists the hidden command:\n%s", args, out)
		}
	}
}

func TestFakeEngineTakesTheOptionsOfTheAdapter(t *testing.T) {
	adapter := fake.New(fake.AdapterOptions{Executable: filepath.Join(t.TempDir(), "spork-program")})
	caps, err := adapter.Capabilities(t.Context(), adapter.BuiltIn())
	if err != nil {
		t.Fatal(err)
	}
	cmd := newFakeEngineCmd()
	for _, option := range caps.Options {
		if cmd.Flags().Lookup(option) == nil {
			t.Errorf("the adapter names the option %q, and the command has no such flag", option)
		}
	}
	if !cmd.Hidden {
		t.Error("the command is not hidden")
	}

	code, out, _ := run(t, fake.Command, "--help")
	if code != ExitOK || !strings.Contains(out, "--key-file") || !strings.Contains(out, "--load-time") {
		t.Errorf("the help of the command: exit code %d:\n%s", code, out)
	}
}

func TestFakeEngineRefusedSettingEndsWithItsOwnCode(t *testing.T) {
	keyFile := fakeEngineKeyFile(t)
	tests := map[string][]string{
		"the failure refuse":      {"--key-file", keyFile, "--fail", "refuse"},
		"a host on the network":   {"--key-file", keyFile, "--host", "0.0.0.0"},
		"a host that is a name":   {"--key-file", keyFile, "--host", "localhost"},
		"another loopback host":   {"--key-file", keyFile, "--host", "::ffff:127.0.0.1"},
		"a negative lifetime":     {"--key-file", keyFile, "--max-lifetime", "-1"},
		"no key file":             {},
		"a key file that is gone": {"--key-file", filepath.Join(t.TempDir(), "no-such-file")},
	}
	for name, args := range tests {
		code, out, errOut := run(t, append([]string{fake.Command}, args...)...)
		if code != fake.ExitRefused {
			t.Errorf("%s: exit code %d, want %d", name, code, fake.ExitRefused)
		}
		// The engine says why in its own log. The command line adds nothing.
		if !strings.Contains(errOut, "refused setting") || strings.Contains(errOut, "spork:") || out != "" {
			t.Errorf("%s: output %q, error output:\n%s", name, out, errOut)
		}
		if strings.Contains(errOut, "msg=listening") {
			t.Errorf("%s: the engine listened:\n%s", name, errOut)
		}
		if strings.Contains(errOut, fakeEngineKey) {
			t.Errorf("%s: the error output holds the key", name)
		}
	}
}

func TestFakeEngineUsageErrors(t *testing.T) {
	keyFile := fakeEngineKeyFile(t)
	code, _, errOut := run(t, fake.Command, "--key-file", keyFile, "--no-such-option")
	if code != ExitUsage || !strings.Contains(errOut, "no-such-option") {
		t.Errorf("an unknown option: exit code %d, want %d:\n%s", code, ExitUsage, errOut)
	}
	code, _, errOut = run(t, fake.Command, "--key-file", keyFile, "--port", "http")
	if code != ExitUsage || !strings.Contains(errOut, "port") {
		t.Errorf("a port that is not a number: exit code %d, want %d:\n%s", code, ExitUsage, errOut)
	}
	code, _, errOut = run(t, fake.Command, "--key-file", keyFile, "serve")
	if code != ExitUsage || !strings.Contains(errOut, "takes options only") || strings.Contains(errOut, "msg=listening") {
		t.Errorf("an argument that is not an option: exit code %d, want %d:\n%s", code, ExitUsage, errOut)
	}
	// The adapter reads the code of a usage error as a setting that the
	// engine refuses, so the two codes must stay the same.
	if ExitUsage != fake.ExitUsage {
		t.Errorf("the usage code of the command line is %d and the one of the fake engine is %d", ExitUsage, fake.ExitUsage)
	}
}

func TestFakeEngineInjectedFailuresEndWithTheirCodes(t *testing.T) {
	keyFile := fakeEngineKeyFile(t)
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantLog  string
	}{
		{"a load that fails", []string{"--fail", "load", "--load-time", "0.05"}, fake.ExitFailed, "out of memory"},
		{"a crash after ready", []string{"--fail", "crash", "--load-time", "0.05", "--crash-after", "0.05"}, fake.ExitCrashed, "crashed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// With no port option the system chooses the port.
			args := append([]string{fake.Command, "--key-file", keyFile, "--max-lifetime", fakeEngineLifetime}, tc.args...)
			code, _, errOut := run(t, args...)
			if code != tc.wantCode || !strings.Contains(errOut, tc.wantLog) || strings.Contains(errOut, "spork:") {
				t.Errorf("exit code %d, want %d and a log with %q:\n%s", code, tc.wantCode, tc.wantLog, errOut)
			}
			if !strings.Contains(errOut, "msg=listening addr=127.0.0.1:") {
				t.Errorf("the engine did not listen on loopback before it failed:\n%s", errOut)
			}
		})
	}
}

// The code of an engine that ended by itself is the exit code of the command.
func TestFakeEngineEndsAfterItsMaximumLifetime(t *testing.T) {
	code, out, errOut := run(t, fake.Command, "--key-file", fakeEngineKeyFile(t), "--load-time", "0", "--max-lifetime", "0.2")
	if code != fake.ExitExpired || out != "" || strings.Contains(errOut, "spork:") {
		t.Errorf("exit code %d, want %d and no output of the command line:\n%s", code, fake.ExitExpired, errOut)
	}
	if !strings.Contains(errOut, "msg=listening addr=127.0.0.1:") || !strings.Contains(errOut, "maximum lifetime") {
		t.Errorf("the engine did not listen, or its log does not name the maximum lifetime:\n%s", errOut)
	}
	if strings.Contains(errOut, fakeEngineKey) {
		t.Error("the error output holds the key")
	}
}

func TestFakeEngineServesUntilItIsStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var log syncBuffer
	cmd := newFakeEngineCmd()
	cmd.SetArgs([]string{
		"--key-file", fakeEngineKeyFile(t), "--load-time", "0", "--model", "brioche-27b",
		"--max-lifetime", fakeEngineLifetime,
	})
	cmd.SetOut(&log)
	cmd.SetErr(&log)
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()

	// The command says where it listens. The test sends its requests only
	// there, so no request can reach another program.
	pattern := regexp.MustCompile(`msg=listening addr=(\S+)`)
	var addr string
	deadline := time.Now().Add(30 * time.Second)
	for addr == "" {
		if m := pattern.FindStringSubmatch(log.String()); m != nil {
			addr = m[1]
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the command ended before it listened: %v\n%s", err, log.String())
		case <-time.After(2 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the command did not listen:\n%s", log.String())
		}
	}
	if host, _, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" {
		t.Fatalf("the command listens on %q, want a port on 127.0.0.1", addr)
	}

	client := engine.NewClient(10 * time.Second)
	defer client.CloseIdleConnections()
	get := func(path, key string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := get("/health", ""); got != http.StatusOK {
		t.Errorf("GET /health: status %d, want 200 for an engine with no load time", got)
	}
	if got := get("/v1/models", ""); got != http.StatusUnauthorized {
		t.Errorf("GET /v1/models with no key: status %d, want 401", got)
	}
	if got := get("/v1/models", fakeEngineKey); got != http.StatusOK {
		t.Errorf("GET /v1/models with the key: status %d, want 200", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the command returned %v after a stop, want no error", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not end after a stop")
	}
	if text := log.String(); !strings.Contains(text, "msg=stopped") || strings.Contains(text, fakeEngineKey) {
		t.Errorf("the log does not say that the engine stopped, or it holds the key:\n%s", text)
	}
}
