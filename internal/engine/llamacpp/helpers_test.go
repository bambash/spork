package llamacpp

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// The recorded help texts of two builds. See testdata/README.md.
const (
	upstreamDir = "upstream-b13504"
	unslothDir  = "unsloth-b13171"
)

func recorded(t *testing.T, dir, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", dir, file))
	if err != nil {
		t.Fatalf("read the recorded text: %v", err)
	}
	return string(data)
}

func recordedHelp(t *testing.T, dir string) string { return recorded(t, dir, "help.stdout.txt") }

func recordedBuilds() []string { return []string{upstreamDir, unslothDir} }

// envRefused reports whether a recipe may not set the variable.
func envRefused(name string) bool {
	_, err := engine.BuildEnv(nil, engine.EnvSpec{Extra: map[string]string{name: "x"}, Refuse: refusedEnv()})
	return engine.HasCode(err, engine.CodeEnvRefused)
}

func newCapturingLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}
