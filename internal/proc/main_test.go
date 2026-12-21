package proc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// The tests that need a real process start this test binary again as a helper.
// The environment variable roleEnv selects what the helper does. No test
// starts any other program.
const (
	roleEnv = "SPORK_PROC_TEST_ROLE"
	// modeEnv says what a helper does when it is asked to stop.
	modeEnv = "SPORK_PROC_TEST_MODE"
	// codeEnv is the exit code of the exit helper.
	codeEnv = "SPORK_PROC_TEST_CODE"
	// logEnv is the log file of the process that the starter helper starts.
	logEnv = "SPORK_PROC_TEST_LOG"
	// runningEnv marks the processes that descend from a run of the tests.
	runningEnv = "SPORK_PROC_TEST_RUNNING"

	// roleTree starts a leaf helper and then waits like a leaf.
	roleTree = "tree"
	// roleLeaf waits until it is stopped.
	roleLeaf = "leaf"
	// roleProgress writes lines that end with a carriage return, then waits.
	roleProgress = "progress"
	// roleDump prints its arguments, environment and folder, and ends.
	roleDump = "dump"
	// roleExit ends at once with the code in codeEnv.
	roleExit = "exit"
	// roleStarter starts a beat helper through a Manager of its own, prints
	// the identity, and ends. It stands for a daemon that has gone away.
	roleStarter = "starter"
	// roleBeat writes a line now and then and stops when it is asked.
	roleBeat = "beat"
	// roleSelf prints its own identity, as a program that records itself
	// does, and then waits like a leaf.
	roleSelf = "self"
	// roleOrphan starts a leaf that prints its identity, and then ends at
	// once. The leaf stays, as a child of a process that has ended.
	roleOrphan = "orphan"

	// modePlain installs no handler: the request ends the helper the way
	// the system ends any program.
	modePlain = "plain"
	// modePolite writes a line and ends with code 0.
	modePolite = "polite"
	// modeIgnore writes a line and goes on.
	modeIgnore = "ignore"

	// signalCommand is the first argument that makes the test binary the
	// stop helper, in the same form as "spork proc-signal <pid>".
	signalCommand = "proc-signal"

	// roleLifetime is the time after which a helper ends by itself. It
	// keeps a helper from staying on the machine when a test run is cut
	// off before its cleanup.
	roleLifetime = 2 * time.Minute
	exitLifetime = 99
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == signalCommand {
		os.Exit(signalHelper(os.Args[2:]))
	}
	if role := os.Getenv(roleEnv); role != "" {
		time.AfterFunc(roleLifetime, func() { os.Exit(exitLifetime) })
		os.Exit(runRole(role))
	}
	// A test that starts this binary without a role would run all tests
	// again, and those would do the same.
	if os.Getenv(runningEnv) != "" {
		fmt.Fprintln(os.Stderr, "the test binary was started by one of its own tests without a helper role")
		os.Exit(2)
	}
	os.Setenv(runningEnv, "1")
	os.Exit(m.Run())
}

// signalHelper is the body of the stop helper: the same call that the hidden
// spork command makes.
func signalHelper(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "the stop helper takes one process ID")
		return 2
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "not a process ID:", args[0])
		return 2
	}
	if err := SendBreak(pid); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func runRole(role string) int {
	switch role {
	case roleTree:
		leaf := exec.Command(os.Args[0])
		leaf.Env = append(os.Environ(), roleEnv+"="+roleLeaf)
		leaf.Stdout = os.Stdout
		leaf.Stderr = os.Stderr
		if err := leaf.Start(); err != nil {
			fmt.Println("root cannot start the leaf:", err)
			return 2
		}
		return waitForStop("root")
	case roleLeaf:
		return waitForStop("leaf")
	case roleBeat:
		return beat()
	case roleProgress:
		for step := 1; step <= 3; step++ {
			fmt.Printf("step %d of 3\r", step)
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(roleLifetime)
		return exitLifetime
	case roleDump:
		return dump()
	case roleExit:
		code, err := strconv.Atoi(os.Getenv(codeEnv))
		if err != nil {
			return 2
		}
		return code
	case roleStarter:
		return starter()
	case roleSelf:
		return self()
	case roleOrphan:
		return orphan()
	default:
		fmt.Fprintln(os.Stderr, "unknown helper role:", role)
		return 2
	}
}

// stopRequests returns the channel that gets the stop request of this
// system, or nil in plain mode.
func stopRequests() chan os.Signal {
	if os.Getenv(modeEnv) == modePlain {
		return nil
	}
	requests := make(chan os.Signal, 4)
	// The break event comes as os.Interrupt on Windows.
	signal.Notify(requests, os.Interrupt, syscall.SIGTERM)
	return requests
}

// waitForStop reports that the helper is ready and then waits for a stop
// request. What it does with the request depends on modeEnv.
func waitForStop(who string) int {
	requests := stopRequests()
	fmt.Printf("%s ready %d\n", who, os.Getpid())
	for {
		// In plain mode the channel is nil, and this receive never returns.
		<-requests
		if os.Getenv(modeEnv) == modePolite {
			fmt.Printf("%s stopping\n", who)
			return 0
		}
		fmt.Printf("%s ignored the request\n", who)
	}
}

// beat writes a numbered line every 20 milliseconds until it is asked to
// stop.
func beat() int {
	requests := make(chan os.Signal, 4)
	signal.Notify(requests, os.Interrupt, syscall.SIGTERM)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for n := 1; ; n++ {
		select {
		case <-requests:
			fmt.Println("beat stopping")
			return 0
		case <-ticker.C:
			fmt.Printf("beat %d\n", n)
		}
	}
}

// dump prints what the helper was started with.
func dump() int {
	for _, arg := range os.Args[1:] {
		fmt.Printf("arg %s\n", arg)
	}
	for _, entry := range os.Environ() {
		fmt.Printf("env %s\n", entry)
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Println("no working directory:", err)
		return 2
	}
	fmt.Printf("dir %s\n", dir)
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Println("cannot read standard input:", err)
		return 2
	}
	fmt.Printf("stdin closed after %d bytes\n", len(input))
	fmt.Fprintln(os.Stderr, "line on standard error")
	return 0
}

// starter starts a beat helper and prints its identity as JSON. It ends
// while the beat helper still runs.
func starter() int {
	id, err := New(nil).Start(context.Background(), Spec{
		Program: os.Args[0],
		Env:     roleEnviron(roleBeat),
		LogFile: os.Getenv(logEnv),
	})
	if err != nil {
		fmt.Println("starter cannot start the beat helper:", err)
		return 2
	}
	saved, err := json.Marshal(id)
	if err != nil {
		fmt.Println("starter cannot save the identity:", err)
		return 2
	}
	fmt.Printf("started %s\n", saved)
	return 0
}

// self prints the identity of this helper as JSON, and then waits until it
// is stopped.
func self() int {
	id, err := New(nil).Self()
	if err != nil {
		fmt.Println("the helper cannot read its own identity:", err)
		return 2
	}
	saved, err := json.Marshal(id)
	if err != nil {
		fmt.Println("the helper cannot save its identity:", err)
		return 2
	}
	fmt.Printf("identity %s\n", saved)
	return waitForStop("self")
}

// roleEnviron returns the complete environment of a helper.
// orphan starts a helper that prints its identity, and then ends. The helper
// is not waited for, and it keeps running after this process has ended.
func orphan() int {
	leaf := exec.Command(os.Args[0])
	leaf.Env = append(os.Environ(), roleEnv+"="+roleSelf)
	leaf.Stdout = os.Stdout
	leaf.Stderr = os.Stderr
	if err := leaf.Start(); err != nil {
		fmt.Println("orphan cannot start the leaf:", err)
		return 2
	}
	fmt.Println("orphan ready", leaf.Process.Pid)
	return 0
}

func roleEnviron(role string, more ...string) []string {
	env := []string{roleEnv + "=" + role}
	// A Windows program needs this variable to load system libraries.
	if root, ok := os.LookupEnv("SYSTEMROOT"); ok {
		env = append(env, "SYSTEMROOT="+root)
	}
	return append(env, more...)
}
