package llamacpp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain runs the test binary as a fake llama-server.exe when it was
// started under that name. The probe tests copy the binary to a folder of
// their own, under that name, and put the behavior in a file beside it.
func TestMain(m *testing.M) {
	if strings.EqualFold(filepath.Base(os.Args[0]), ExecutableName) {
		fakeServer()
		return
	}
	code := m.Run()
	for _, dir := range fakeDirs {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

// fakeDirs are the folders that fakeProgram made.
var fakeDirs []string

// Names of the files that steer the fake program, beside it.
const (
	fakeBehaviorFile = "fake-behavior"
	fakeVersionFile  = "fake-version"
	fakeArgsFile     = "fake-args"
)

func fakeServer() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(70)
	}
	dir := filepath.Dir(exe)
	mode, _ := os.ReadFile(filepath.Join(dir, fakeBehaviorFile))
	version, _ := os.ReadFile(filepath.Join(dir, fakeVersionFile))
	if f, err := os.OpenFile(filepath.Join(dir, fakeArgsFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
		f.Close()
	}
	switch strings.TrimSpace(string(mode)) {
	case "stdout":
		os.Stdout.Write(version)
	case "nonsense":
		fmt.Fprintln(os.Stderr, "this is not a version text")
	case "hang":
		time.Sleep(time.Minute)
	case "fail":
		fmt.Fprintln(os.Stderr, "error")
		os.Exit(3)
	default:
		os.Stderr.Write(version)
	}
	os.Exit(0)
}
