package prep

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

// rolePrefix starts the name of the script that selects what this test binary does
// when it runs as the fake converter. The role is in the script path, not in the
// environment, because the converter gets only the allow-listed variables.
const rolePrefix = "prep-role-"

// TestMain runs the fake converter when the script path of the arguments names a
// role. Otherwise it runs the tests.
func TestMain(m *testing.M) {
	if role := roleOf(os.Args); role != "" {
		os.Exit(converterRole(role))
	}
	os.Exit(m.Run())
}

// roleOf returns the role named by the script of a converter run, or "". The
// arguments are the program, the six interpreter flags, and then the script.
func roleOf(args []string) string {
	if len(args) < 8 || args[1] != "-E" {
		return ""
	}
	name := filepath.Base(args[7])
	role, ok := strings.CutPrefix(name, rolePrefix)
	if !ok {
		return ""
	}
	role, ok = strings.CutSuffix(role, ".py")
	if !ok {
		return ""
	}
	return role
}

// converterRole acts as the converter of the role. ok writes a pack, fail stops
// with an error, and hang writes a partial file and waits to be stopped.
func converterRole(role string) int {
	out := argAfter(os.Args, "--out")
	switch role {
	case "ok":
		fmt.Printf("%s\n", converterSectionRowText("layers/0", 0.001, 100))
		fmt.Printf("%s\n", converterSectionRowText("tokenizer", 0.001, 100))
		secs := []testSection{{Name: "layers/0", Data: []byte("layer")}, {Name: "tokenizer", Data: []byte("tok")}}
		if err := writePackFile(out, secs, packOpts{}); err != nil {
			fmt.Printf("convert: %v\n", err)
			return 1
		}
		fmt.Printf("done: 2 sections, 0.001 GiB, 1.0 s -> %s\n", out)
		return 0
	case "fail":
		fmt.Println("convert: example failure")
		return 1
	case "hang":
		_ = os.WriteFile(filepath.Join(filepath.Dir(out), ".example.partial"), []byte("partial"), 0o600)
		fmt.Println(converterSectionRowText("layers/0", 0.001, 100))
		time.Sleep(time.Minute)
		return 1
	case "worker":
		return workerRole()
	case "spawn":
		return spawnWorker()
	case "ok-worker":
		if code := runChild("spawn"); code != 0 {
			return code
		}
		return converterRole("ok")
	case "fail-worker":
		if code := runChild("spawn"); code != 0 {
			return code
		}
		return converterRole("fail")
	case "hang-worker":
		if code := runChild("spawn"); code != 0 {
			return code
		}
		return converterRole("hang")
	}
	return 2
}

// workerRole is the worker of the group tests. It prints its identity, and it waits.
// The minute bounds a test run that is cut off.
func workerRole() int {
	self, err := proc.New(nil).Self()
	if err != nil {
		fmt.Fprintf(os.Stderr, "identify the worker: %v\n", err)
		return 2
	}
	data, err := json.Marshal(self)
	if err != nil {
		return 2
	}
	fmt.Printf("identity %s\n", data)
	time.Sleep(time.Minute)
	return 0
}

// spawnWorker starts the worker and prints its identity. It does not wait for the
// worker, so the worker has no parent when this process ends.
func spawnWorker() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "find the test binary: %v\n", err)
		return 2
	}
	cmd := exec.Command(exe, roleArgs("worker")...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pipe the worker: %v\n", err)
		return 2
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start the worker: %v\n", err)
		return 2
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		fmt.Fprintf(os.Stderr, "read the worker identity: %v\n", err)
		return 2
	}
	fmt.Print(line)
	return 0
}

// runChild runs this test binary in another role, with the same interpreter flags,
// and waits for it. Its output goes to the output of this process.
func runChild(role string) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "find the test binary: %v\n", err)
		return 2
	}
	cmd := exec.Command(exe, roleArgs(role)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "run the %s role: %v\n", role, err)
		return 2
	}
	return 0
}

// roleArgs returns the arguments that start this test binary in the role: the
// interpreter flags of this process, and the script that names the role.
func roleArgs(role string) []string {
	return append(append([]string(nil), os.Args[1:7]...), filepath.Join(filepath.Dir(os.Args[7]), rolePrefix+role+".py"))
}

// converterSectionRowText returns a section row in the form of the converter.
func converterSectionRowText(name string, gib float64, mbs int) string {
	return fmt.Sprintf("  %-44s %9.3f GiB %9d MB/s", name, gib, mbs)
}

// argAfter returns the argument that follows flag, or "".
func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}
