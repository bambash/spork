package vllm

import (
	"context"
	"testing"
	"time"
)

func TestLimitedBufferKeepsTheStart(t *testing.T) {
	b := limitedBuffer{max: 5}
	for _, chunk := range []string{"ab", "cdef", "gh"} {
		n, err := b.Write([]byte(chunk))
		if n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if got := b.buf.String(); got != "abcde" {
		t.Fatalf("got %q", got)
	}
}

func TestExecRunner(t *testing.T) {
	file := abs(t, "testdata/serve-help.txt")
	run := func(role string, timeout time.Duration) (RunResult, error) {
		r := roleRunner{role: role, file: file}
		return r.Run(context.Background(), RunSpec{Args: []string{"serve", "--help"}, Env: nil, Timeout: timeout})
	}
	res, err := run("help", 30*time.Second)
	if err != nil || res.ExitCode != 0 || len(res.Stdout) == 0 || len(res.Stderr) == 0 {
		t.Fatalf("a run to its end: %+v %v", res, err)
	}
	res, err = run("fail", 30*time.Second)
	if err != nil || res.ExitCode != 3 {
		t.Fatalf("a program that fails: %+v %v", res, err)
	}
	if _, err := run("sleep", 200*time.Millisecond); err == nil {
		t.Fatal("a program that outlives its time gave no error")
	}
	if _, err := (execRunner{}).Run(context.Background(), RunSpec{Path: "x"}); err == nil {
		t.Fatal("a run with no time limit")
	}
	if _, err := (execRunner{}).Run(context.Background(), RunSpec{Path: abs(t, "testdata/missing.exe"), Timeout: time.Second}); err == nil {
		t.Fatal("a program that does not exist")
	}
}
