package enginemgr

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// roleEnv selects what the helper process does. A test starts the test binary
// again with this variable set, so no test starts another program.
const roleEnv = "SPORK_ENGINEMGR_TEST_ROLE"

func TestMain(m *testing.M) {
	if role := os.Getenv(roleEnv); role != "" {
		os.Exit(play(role))
	}
	os.Exit(m.Run())
}

// play is the helper process. An unknown role gives code 99, which a test
// reads as a broken helper.
func play(role string) int {
	switch role {
	case "print-and-hang":
		fmt.Fprintln(os.Stdout, "an invented answer line")
		fmt.Fprintln(os.Stderr, "an invented log line")
		time.Sleep(time.Minute)
		return 0
	}
	return 99
}
