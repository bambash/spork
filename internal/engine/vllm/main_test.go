package vllm

import (
	"fmt"
	"os"
	"time"
)

// The test binary stands in for the program of the port: a test runs it again
// with these variables set, and it plays one role and ends.
const (
	roleEnv = "SPORK_VLLM_TEST_ROLE"
	fileEnv = "SPORK_VLLM_TEST_FILE"
)

func init() {
	role := os.Getenv(roleEnv)
	if role == "" {
		return
	}
	switch role {
	case "help":
		// "serve --help=all" and "serve --help" both print the file.
		data, err := os.ReadFile(os.Getenv(fileEnv))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(9)
		}
		os.Stdout.Write(data)
		fmt.Fprintln(os.Stderr, "W1219 a warning that stays on standard error")
		os.Exit(0)
	case "help-plain-only":
		// A build that does not know "--help=all".
		if len(os.Args) > 2 && os.Args[2] == "--help=all" {
			fmt.Fprintln(os.Stderr, "vllm serve: error: unrecognized arguments: --help=all")
			os.Exit(2)
		}
		data, _ := os.ReadFile(os.Getenv(fileEnv))
		os.Stdout.Write(data)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "boom")
		os.Exit(3)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "nonsense":
		fmt.Println("this is not what a program of the port prints")
		os.Exit(0)
	case "check":
		// The port's check: the file holds its answer. The arguments are
		// checked here, so a change of them fails the test.
		want := []string{"-I", "-m", "vllm._rtx_spark.runtime.check", "doctor", "--json"}
		for i, w := range want {
			if len(os.Args) <= i+1 || os.Args[i+1] != w {
				fmt.Fprintf(os.Stderr, "unexpected arguments %v\n", os.Args[1:])
				os.Exit(8)
			}
		}
		data, _ := os.ReadFile(os.Getenv(fileEnv))
		os.Stdout.Write(data)
		os.Exit(0)
	}
	os.Exit(7)
}
