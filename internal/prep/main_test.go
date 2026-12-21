package prep

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rolePrefix starts the name of the script that selects what this test binary does
// when it runs as the fake converter. The role is in the script path, not in the
// environment, because the converter gets only the allow-listed variables.
const rolePrefix = "prep-role-"

// TestMain runs the fake converter when the script path of the arguments names a
// role. Otherwise it runs the tests. The fake converter ignores the interpreter
// flags, as an interpreter runs its script.
func TestMain(m *testing.M) {
	if role := roleOf(os.Args); role != "" {
		os.Exit(converterRole(role))
	}
	os.Exit(m.Run())
}

// roleOf returns the role named by the script of a converter run, or "".
// The script is the sixth argument: the interpreter flags come first.
func roleOf(args []string) string {
	if len(args) < 6 || args[1] != "-I" {
		return ""
	}
	name := filepath.Base(args[5])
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
	}
	return 2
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
