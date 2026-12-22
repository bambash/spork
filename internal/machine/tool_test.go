package machine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The fake tool is this test program itself. A test starts it as the tool,
// and it acts by the mode that it finds in ProgramFiles, which is one of the
// two variables that the tool gets.
const fakeToolPrefix = "spork-fake-smi:"

func TestMain(m *testing.M) {
	if mode, isTool := strings.CutPrefix(os.Getenv("ProgramFiles"), fakeToolPrefix); isTool {
		os.Exit(runFakeTool(mode))
	}
	os.Exit(m.Run())
}

// runFakeTool acts as the NVIDIA tool in the given mode and returns the exit
// code.
func runFakeTool(mode string) int {
	switch mode {
	case "ok":
		fmt.Print(referenceListing)
	case "arguments":
		for _, arg := range os.Args[1:] {
			fmt.Println("arg", arg)
		}
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if name != "" { // Windows keeps names that start with "=".
				fmt.Println("env", name)
			}
		}
	case "fail":
		fmt.Fprintln(os.Stderr, "Failed to initialize NVML: Example failure")
		return 9
	case "fail silently":
		return 4
	case "hang":
		time.Sleep(time.Minute)
	case "flood":
		line := strings.Repeat("x", 1023) + "\n"
		for range 128 {
			fmt.Print(line)
		}
	}
	return 0
}

// fakeSMI returns a runner that starts this test program as the tool, in a
// mode.
func fakeSMI(t *testing.T, mode string) *smi {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test program: %v", err)
	}
	return &smi{
		goos: "linux",
		getenv: func(name string) string {
			if name == "ProgramFiles" {
				return fakeToolPrefix + mode
			}
			return ""
		},
		lookPath: func(string) (string, error) { return self, nil },
	}
}

func TestTheQueryIsPinned(t *testing.T) {
	if queryFields != "--query-gpu=index,memory.total,driver_version,name" {
		t.Errorf("queryFields = %q", queryFields)
	}
	if queryFormat != "--format=csv,noheader,nounits" {
		t.Errorf("queryFormat = %q", queryFormat)
	}
}

func TestQueryRunsTheToolWithTheQueryAndNothingElse(t *testing.T) {
	t.Setenv("SPORK_TEST_LEAK", "1")
	output, err := fakeSMI(t, "arguments").Query(context.Background())
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	var args, env []string
	for line := range strings.Lines(string(output)) {
		kind, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch kind {
		case "arg":
			args = append(args, value)
		case "env":
			env = append(env, value)
		}
	}
	if want := []string{queryFields, queryFormat}; !slices.Equal(args, want) {
		t.Errorf("the tool got the arguments %q, want %q", args, want)
	}
	// Windows adds a few variables of its own to every process, so the
	// test looks for the variables of this process instead.
	for _, name := range env {
		for _, leaked := range []string{"SPORK_TEST_LEAK", "PATH", "HOME", "USERPROFILE", "TEMP"} {
			if strings.EqualFold(name, leaked) {
				t.Errorf("the tool got the variable %s of the environment of Spork", name)
			}
		}
	}
	if !slices.ContainsFunc(env, func(name string) bool { return strings.EqualFold(name, "ProgramFiles") }) {
		t.Errorf("the tool got the variables %q, want ProgramFiles among them", env)
	}
}

func TestQueryReturnsTheOutputOfTheTool(t *testing.T) {
	output, err := fakeSMI(t, "ok").Query(context.Background())
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if got := strings.ReplaceAll(string(output), "\r\n", "\n"); got != strings.ReplaceAll(referenceListing, "\r\n", "\n") {
		t.Errorf("Query = %q, want the reference listing", output)
	}
}

func TestQueryReportsAToolThatFails(t *testing.T) {
	_, err := fakeSMI(t, "fail").Query(context.Background())
	var exit *ToolExitError
	if !errors.As(err, &exit) {
		t.Fatalf("Query error = %v, want a *ToolExitError", err)
	}
	if exit.Code != 9 || !strings.Contains(exit.Line, "Failed to initialize NVML") {
		t.Errorf("ToolExitError = %+v, want the code 9 and the first line of the tool", exit)
	}

	_, err = fakeSMI(t, "fail silently").Query(context.Background())
	if !errors.As(err, &exit) || exit.Code != 4 || exit.Line != "" {
		t.Errorf("Query error = %v, want the code 4 and no line", err)
	}
}

func TestQueryEndsAToolThatDoesNotEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := fakeSMI(t, "hang").Query(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Query error = %v, want the end of the context", err)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("Query took %v, want it to return soon after the time limit", elapsed)
	}
}

func TestQueryRefusesTooMuchOutput(t *testing.T) {
	_, err := fakeSMI(t, "flood").Query(context.Background())
	if !errors.Is(err, ErrToolOutput) {
		t.Errorf("Query error = %v, want ErrToolOutput", err)
	}
}

func TestQueryWithAToolThatIsNotThere(t *testing.T) {
	missing := &smi{
		goos:     "linux",
		getenv:   func(string) string { return "" },
		lookPath: func(string) (string, error) { return "", errors.New("not found") },
	}
	if _, err := missing.Query(context.Background()); !errors.Is(err, ErrToolMissing) {
		t.Errorf("Query error = %v, want ErrToolMissing", err)
	}
}

func TestFindUsesNativeNameOnLinux(t *testing.T) {
	var asked string
	program := filepath.Join(t.TempDir(), "nvidia-smi")
	tool := &smi{goos: "linux", getenv: func(string) string { return "" }, lookPath: func(name string) (string, error) {
		asked = name
		return program, nil
	}}
	got, err := tool.find()
	if err != nil || got != program || asked != "nvidia-smi" {
		t.Errorf("find = %q, %v, asked %q; want native nvidia-smi", got, err, asked)
	}
}

func TestEnvironmentOmitsLinuxLibraryPath(t *testing.T) {
	tool := &smi{goos: "linux", getenv: func(name string) string {
		if name == "LD_LIBRARY_PATH" {
			return "/cuda/lib"
		}
		return ""
	}}
	if got := tool.environment(); slices.Contains(got, "LD_LIBRARY_PATH=/cuda/lib") {
		t.Errorf("environment = %v, must not contain LD_LIBRARY_PATH", got)
	}
}

func TestFindDoesNotTryWindowsNameOnLinux(t *testing.T) {
	var asked []string
	tool := &smi{goos: "linux", getenv: func(string) string { return "" }, lookPath: func(name string) (string, error) {
		asked = append(asked, name)
		return "", errors.New("not found")
	}}
	_, err := tool.find()
	if !errors.Is(err, ErrToolMissing) {
		t.Fatalf("find error = %v, want ErrToolMissing", err)
	}
	if !slices.Equal(asked, []string{toolName, wslToolPath}) {
		t.Errorf("lookups = %q, want %q", asked, []string{toolName, wslToolPath})
	}
}

func TestFindUsesTheWSLPathWhenPATHHasNoTool(t *testing.T) {
	program := filepath.Join(t.TempDir(), toolName)
	tool := &smi{goos: "linux", getenv: func(string) string { return "" }, lookPath: func(name string) (string, error) {
		if name == wslToolPath {
			return program, nil
		}
		return "", errors.New("not found")
	}}
	got, err := tool.find()
	if err != nil || got != program {
		t.Errorf("find = %q, %v, want %q", got, err, program)
	}
}

func TestFindTheTool(t *testing.T) {
	root := t.TempDir()
	system := filepath.Join(root, "System32")
	if err := os.Mkdir(system, 0o755); err != nil {
		t.Fatal(err)
	}
	inSystem := filepath.Join(system, toolFile)
	if err := os.WriteFile(inSystem, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	onPath := filepath.Join(t.TempDir(), toolFile)

	tests := []struct {
		name     string
		goos     string
		root     string
		lookPath func(string) (string, error)
		want     string
		wantErr  error
	}{
		{name: "the system folder first", goos: "windows", root: root,
			lookPath: func(string) (string, error) { return onPath, nil }, want: inSystem},
		{name: "PATH when the system folder has none", goos: "windows", root: t.TempDir(),
			lookPath: func(string) (string, error) { return onPath, nil }, want: onPath},
		{name: "PATH when SystemRoot is not a full path", goos: "windows", root: "Windows",
			lookPath: func(string) (string, error) { return onPath, nil }, want: onPath},
		{name: "no system folder on another system", goos: "linux", root: root,
			lookPath: func(string) (string, error) { return onPath, nil }, want: onPath},
		{name: "a file of another kind on PATH", goos: "windows", root: t.TempDir(),
			lookPath: func(string) (string, error) { return filepath.Join(t.TempDir(), "nvidia-smi.cmd"), nil }, wantErr: ErrToolMissing},
		{name: "a path that is not a full path", goos: "linux",
			lookPath: func(string) (string, error) { return "nvidia-smi", nil }, wantErr: ErrToolMissing},
		{name: "nothing on PATH", goos: "windows", root: t.TempDir(),
			lookPath: func(string) (string, error) { return "", errors.New("not found") }, wantErr: ErrToolMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := &smi{goos: tt.goos, lookPath: tt.lookPath, getenv: func(name string) string {
				if name == "SystemRoot" {
					return tt.root
				}
				return ""
			}}
			got, err := tool.find()
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("find = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCappedBuffer(t *testing.T) {
	buffer := &cappedBuffer{limit: 5}
	for _, text := range []string{"ab", "cd", "efg"} {
		if n, err := buffer.Write([]byte(text)); n != len(text) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", text, n, err)
		}
	}
	if !bytes.Equal(buffer.data, []byte("abcde")) || !buffer.dropped {
		t.Errorf("buffer = %q, dropped %t; want %q, true", buffer.data, buffer.dropped, "abcde")
	}
}

func TestMessageText(t *testing.T) {
	long := strings.Repeat("é", 300)
	tests := []struct{ name, in, want string }{
		{"plain", "  Example text \r\n", "Example text"},
		{"control characters", "a\x1b[2Jb\tc", "a [2Jb c"},
		{"bad bytes", "a\xffb", "a\uFFFDb"},
	}
	for _, tt := range tests {
		if got := messageText(tt.in); got != tt.want {
			t.Errorf("%s: messageText = %q, want %q", tt.name, got, tt.want)
		}
	}
	got := messageText(long)
	if !strings.HasSuffix(got, "...") || len(got) > maxMessageLine+3 || strings.ContainsRune(got, '\uFFFD') {
		t.Errorf("messageText of a long text = %d bytes %q", len(got), got)
	}
}

// The look-up asks for the whole file name, so a script of the same name in
// an earlier folder of PATH is never found.
func TestFindAsksForTheWholeFileName(t *testing.T) {
	var asked string
	tool := &smi{goos: "windows", getenv: func(string) string { return "" },
		lookPath: func(file string) (string, error) { asked = file; return "", errors.New("not found") }}
	_, _ = tool.find()
	if asked != "nvidia-smi.exe" {
		t.Errorf("the look-up asked for %q, want nvidia-smi.exe", asked)
	}
}

func TestLookUpOnPathSkipsAScript(t *testing.T) {
	early, late := t.TempDir(), t.TempDir()
	names := map[string]string{"nvidia-smi.cmd": early, "nvidia-smi.bat": early, toolFile: late}
	if runtime.GOOS != "windows" {
		names[toolName] = late
	}
	for name, folder := range names {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", early+string(os.PathListSeparator)+late)
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	}
	tool := newSMI()
	tool.getenv = func(string) string { return "" } // no system folder
	got, err := tool.find()
	if runtime.GOOS != "windows" {
		if err != nil || filepath.Dir(got) != late || filepath.Base(got) != toolName {
			t.Errorf("find = %q, %v; want the native tool in the later folder", got, err)
		}
		return
	}
	if err != nil || filepath.Dir(got) != late || !strings.EqualFold(filepath.Base(got), toolFile) {
		t.Errorf("find = %q, %v; want the .exe in the later folder", got, err)
	}
}
