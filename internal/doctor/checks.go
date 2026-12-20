package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// homeWritable checks that Spork can write to its home directory. It writes
// one small file there and removes it again. It reads and writes nothing
// outside the home directory.
func homeWritable(layout config.Layout) Check {
	return Check{
		ID: "home-writable", Title: "The home directory is writable", Group: GroupSpork,
		Run: func(context.Context) Result {
			evidence := []apitypes.DoctorEvidence{{Label: "home", Value: layout.Home}}
			info, err := os.Stat(layout.Home)
			if errors.Is(err, fs.ErrNotExist) {
				return Result{Status: apitypes.DoctorInfo, Summary: "The home directory does not exist yet.",
					Explanation: "Spork makes it at its first start.", Evidence: evidence}
			}
			if err != nil {
				return homeFailure("Spork cannot read its home directory.", err, evidence)
			}
			if !info.IsDir() {
				return Result{Status: apitypes.DoctorFail, Summary: "The home directory is a file, not a folder.",
					Explanation: "Move the file away, or set SPORK_HOME to a folder.", Evidence: evidence}
			}
			f, err := os.CreateTemp(layout.Home, ".doctor-*.tmp")
			if err != nil {
				return homeFailure("Spork cannot write to its home directory.", err, evidence)
			}
			name := f.Name()
			_, werr := f.WriteString("spork")
			cerr := f.Close()
			rerr := os.Remove(name)
			if err := errors.Join(werr, cerr); err != nil {
				return homeFailure("Spork cannot write to its home directory.", err, evidence)
			}
			if rerr != nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork wrote a test file to its home directory and cannot remove it.",
					Explanation: "Remove the file " + name + " by hand.", Evidence: append(evidence, apitypes.DoctorEvidence{Label: "error", Value: rerr.Error()})}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Spork can write to its home directory.", Evidence: evidence}
		},
	}
}

// homeFailure is the fail result of the home check for an error.
func homeFailure(summary string, err error, evidence []apitypes.DoctorEvidence) Result {
	return Result{Status: apitypes.DoctorFail, Summary: summary,
		Explanation: "Spork keeps its settings, state and logs there. Check the access rights of the folder, or set SPORK_HOME to a folder that you can write to.",
		Evidence:    append(evidence, apitypes.DoctorEvidence{Label: "error", Value: err.Error()})}
}

// portsFree checks that the control port and the gateway port of the
// settings are free, or held by the running Spork daemon. It binds only
// these two ports, on the loopback address, and closes the listener at
// once. It connects to nothing. A port that the daemon holds is not bound at
// all, and port 0 means that the system chooses a port.
//
// The check binds loopback only, whatever gateway.host says. A bind to
// another address can make the Windows firewall ask the person at the
// machine, and the check must not do that.
func portsFree(cfg config.Config, daemonPorts func(context.Context) []int) Check {
	return Check{
		ID: "ports-free", Title: "The ports of Spork are free", Group: GroupSpork,
		Run: func(ctx context.Context) Result {
			var held []int
			if daemonPorts != nil {
				held = daemonPorts(ctx)
			}
			ports := []struct {
				key  string
				port int
			}{
				{"control.port", cfg.Control.Port},
				{"gateway.port", cfg.Gateway.Port},
			}
			evidence := []apitypes.DoctorEvidence{}
			var taken []string
			for _, p := range ports {
				text, free := portState(ctx, p.port, held)
				evidence = append(evidence, apitypes.DoctorEvidence{Label: p.key, Value: text})
				if !free {
					taken = append(taken, p.key)
				}
			}
			if len(taken) > 0 {
				return Result{Status: apitypes.DoctorFail,
					Summary: "Another program holds a port of Spork: " + strings.Join(taken, ", ") + ".",
					Explanation: "Spork cannot start while another program holds one of its ports. Close that program, " +
						"or choose another port with \"spork config set " + taken[0] + " <port>\".",
					Evidence: evidence}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "The ports of Spork are free or held by Spork.", Evidence: evidence}
		},
	}
}

// portState says whether a port is free for Spork, and why, in words. It
// binds the port on 127.0.0.1 only.
func portState(ctx context.Context, port int, held []int) (string, bool) {
	switch {
	case port == 0:
		return "chosen by the system at each start", true
	case slices.Contains(held, port):
		return fmt.Sprintf("%d, held by the running Spork daemon", port), true
	}
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Sprintf("%d, Spork cannot bind it: %v", port, err), false
	}
	_ = l.Close()
	return fmt.Sprintf("%d, free", port), true
}
