package basalt

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

// The tests that need a real process start this test binary again as a
// helper. The environment variable roleEnv selects what the helper does. No
// test starts any other program, and in particular never Basalt.
const (
	roleEnv = "SPORK_BASALT_TEST_ROLE"
	// modeEnv says how the helper that plays "config check" answers.
	modeEnv = "SPORK_BASALT_TEST_MODE"
	// copyEnv names a file where the helper copies the settings file that it
	// was given, so the test can read it.
	copyEnv = "SPORK_BASALT_TEST_COPY"
	// keyEnv holds a text that must not be in the settings file.
	keyEnv = "SPORK_BASALT_TEST_KEY"
)

func TestMain(m *testing.M) {
	// The live test lets proc.Stop run this binary as its stop helper.
	if len(os.Args) == 3 && os.Args[1] == "proc-signal" {
		pid, err := strconv.Atoi(os.Args[2])
		if err != nil || proc.SendBreak(pid) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if role := os.Getenv(roleEnv); role != "" {
		os.Exit(play(role))
	}
	os.Exit(m.Run())
}

// play is the helper process.
func play(role string) int {
	switch role {
	case "echo":
		fmt.Fprint(os.Stdout, "out text")
		fmt.Fprint(os.Stderr, "err text")
		return 7
	case "silent":
		return 0
	case "hang":
		time.Sleep(time.Minute)
		return 0
	case "flood":
		chunk := []byte(strings.Repeat("x", 64<<10))
		for range 160 {
			_, _ = os.Stdout.Write(chunk)
		}
		return 0
	case "stdin":
		n, _ := io.Copy(io.Discard, os.Stdin)
		fmt.Fprintf(os.Stdout, "stdin bytes: %d", n)
		return 0
	case "env":
		for _, entry := range os.Environ() {
			fmt.Fprintln(os.Stdout, entry)
		}
		return 0
	case "cwd":
		dir, _ := os.Getwd()
		fmt.Fprint(os.Stdout, dir)
		return 0
	case "config-check":
		return playConfigCheck()
	}
	fmt.Fprintln(os.Stderr, "unknown role", role)
	return 99
}

// playConfigCheck plays "basalt config check FILE --json".
func playConfigCheck() int {
	args := os.Args[1:]
	if len(args) != 4 || args[0] != "config" || args[1] != "check" || args[3] != "--json" {
		fmt.Fprintln(os.Stderr, "unexpected arguments")
		return 99
	}
	data, err := os.ReadFile(args[2])
	if err != nil {
		return 99
	}
	if dst := os.Getenv(copyEnv); dst != "" {
		_ = os.WriteFile(dst, data, 0o600)
	}
	if key := os.Getenv(keyEnv); key != "" && strings.Contains(string(data), key) {
		fmt.Fprintln(os.Stdout, `{"file":"x","ok":false,"errors":[{"path":null,"message":"the key is in the file"}]}`)
		return 1
	}
	switch os.Getenv(modeEnv) {
	case "ok":
		fmt.Fprintln(os.Stdout, `{"file":"x","ok":true,"errors":[]}`)
		return 0
	case "two-errors":
		fmt.Fprintln(os.Stdout, `{"file":"x","ok":false,"errors":[`+
			`{"path":"models[0].kv","message":"kv: int4 is not one of fp16, int8"},`+
			`{"path":"server.max-queue","message":"max-queue: must be a whole number\nsecond line"}]}`)
		return 1
	case "other-errors":
		var doc struct {
			Models []struct {
				Model string `json:"model"`
			} `json:"models"`
		}
		_ = json.Unmarshal(data, &doc)
		pack, _ := json.Marshal("cannot use " + doc.Models[0].Model)
		fmt.Fprintln(os.Stdout, `{"file":"x","ok":false,"errors":[`+
			`{"path":null,"message":"the file is not a version 2 file"},`+
			`{"path":"--pilora","message":"the engine has no flag --pilora"},`+
			`{"path":"engine","message":"an engine flag that the binary lacks"},`+
			`{"path":"models[0].model","message":`+string(pack)+`}]}`)
		return 1
	case "failed-without-errors":
		fmt.Fprintln(os.Stdout, `{"file":"x","ok":false,"errors":[]}`)
		return 1
	case "exit2":
		fmt.Fprintln(os.Stderr, "could not check: the Python environment is missing")
		return 2
	case "not-json":
		fmt.Fprintln(os.Stdout, "Traceback (most recent call last): boom")
		return 1
	case "no-ok-field":
		fmt.Fprintln(os.Stdout, `{"file":"x"}`)
		return 0
	case "hang":
		time.Sleep(time.Minute)
		return 0
	}
	return 99
}
