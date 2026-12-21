package vllm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/bambash/spork/internal/engine"
)

// The codes of the problems that SelfCheck finds. The check names that fail
// follow the prefix.
const (
	// ProblemSelfCheckUnreadable means that the check ran and its answer was
	// not the JSON that the adapter expects.
	ProblemSelfCheckUnreadable = "self_check_unreadable"
	// ProblemSelfCheckPrefix starts the code of a failed check, as
	// "self_check_python".
	ProblemSelfCheckPrefix = "self_check_"
)

// selfCheckReply is the JSON of the port's check.
type selfCheckReply struct {
	OK     *bool `json:"ok"`
	Checks []struct {
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	} `json:"checks"`
}

// SelfCheck runs the port's own check and returns a problem for each check
// that failed. An empty list means that every check passed.
//
// The check imports the engine library and can touch the GPU, so it is slow
// (up to ten minutes) and uses memory. Call it only when the user asks, for
// example from the doctor, and never on a machine that is serving a model
// unless the user agreed. It is not part of Probe.
//
// The call fails with CodeSelfCheckFailed when the program cannot run or
// gives no answer in time. A program that ran and printed something that is
// not the expected JSON gives one problem, ProblemSelfCheckUnreadable.
func (a *Adapter) SelfCheck(ctx context.Context, inst engine.Installation) ([]engine.Problem, error) {
	if inst.Engine != engine.VLLM {
		return nil, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation belongs to the engine %q, not to vLLM", inst.Engine)
	}
	python := filepath.Join(inst.Root, venvDir, scriptsDir, pythonExe)
	env, err := a.programEnv()
	if err != nil {
		return nil, fmt.Errorf("build the environment for the check: %w", err)
	}
	// -I keeps the user's Python variables and folders out of the run.
	res, err := a.runner.Run(ctx, RunSpec{
		Path: python, Args: []string{"-I", "-m", a.checkModule, "doctor", "--json"},
		Dir: inst.Root, Env: env, Timeout: a.checkTime,
	})
	if err != nil {
		return nil, engine.NewError(CodeSelfCheckFailed, "",
			"the check of the port did not finish: %s", sanitize(err.Error()))
	}
	problems, readable := answerProblems(res.Stdout)
	if !readable {
		return []engine.Problem{{Code: ProblemSelfCheckUnreadable,
			Message: "The check of the port ran and its answer cannot be read. Install the port again."}}, nil
	}
	return problems, nil
}

// ReadCheckAnswer reads the standard output of the port's check the way
// SelfCheck does, and returns one problem for each check that failed. An empty
// list means that every check passed. An answer that cannot be read is an
// error. The install of the port uses it, so both read the answer alike.
func ReadCheckAnswer(stdout []byte) ([]engine.Problem, error) {
	problems, readable := answerProblems(stdout)
	if !readable {
		return nil, errors.New("the answer of the check of the port cannot be read")
	}
	return problems, nil
}

// answerProblems returns the problems that an answer of the check names. It
// reports false when the text is not the answer.
func answerProblems(stdout []byte) ([]engine.Problem, bool) {
	reply, ok := readSelfCheck(stdout)
	if !ok {
		return nil, false
	}
	var problems []engine.Problem
	natives := 0
	for _, c := range reply.Checks {
		if c.OK {
			continue
		}
		name, known := knownCheck(c.Name)
		if !known {
			// The other checks are the native libraries, named by their
			// path. Count them and name none.
			natives++
			continue
		}
		problems = append(problems, engine.Problem{
			Code: ProblemSelfCheckPrefix + name,
			Message: fmt.Sprintf("The check of the port failed for %s: it found %q. Install the port again.",
				c.Name, sanitizeDetail(c.Detail)),
		})
	}
	if natives > 0 {
		problems = append(problems, engine.Problem{
			Code:    ProblemSelfCheckPrefix + "native_libraries",
			Message: fmt.Sprintf("The check of the port found %d native libraries that are missing or not built for Arm64. Install the port again.", natives),
		})
	}
	if len(problems) == 0 && !*reply.OK {
		problems = append(problems, engine.Problem{Code: ProblemSelfCheckUnreadable,
			Message: "The check of the port says that it failed and names no check. Install the port again."})
	}
	return problems, true
}

// readSelfCheck reads the JSON of the check. It reports false for a text that
// is not that JSON.
func readSelfCheck(data []byte) (selfCheckReply, bool) {
	var reply selfCheckReply
	if err := json.Unmarshal(data, &reply); err != nil {
		return selfCheckReply{}, false
	}
	return reply, reply.OK != nil
}

// knownCheck returns the code part of a check that has a plain name.
func knownCheck(name string) (string, bool) {
	switch name {
	case "platform", "python", "vllm", "torch":
		return name, true
	case "triton-windows":
		return "triton", true
	case "flash-attn":
		return "flash_attn", true
	}
	return "", false
}

// sanitizeDetail keeps a short plain text of a check detail.
func sanitizeDetail(text string) string {
	out := make([]rune, 0, len(text))
	for _, r := range text {
		if len(out) >= 60 {
			break
		}
		if r >= ' ' && r < 0x7f {
			out = append(out, r)
		}
	}
	return string(out)
}
