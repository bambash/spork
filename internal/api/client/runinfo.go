package client

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

// runFileMode is the mode of the run file. Nobody but the owner has a
// reason to read it.
const runFileMode = 0o600

// RunInfo is the content of the run file: where the running daemon is and
// what it is. The daemon writes the file when its listeners are bound, and
// the command line and the tray read it to find the daemon.
type RunInfo struct {
	// PID is the process ID of the daemon.
	PID int `json:"pid"`
	// Created is the creation stamp that the system gave the daemon
	// process. The system gives the ID of an ended process to a new one, so
	// only the ID and the stamp together name the daemon. It is zero when
	// the writer does not know it.
	//
	// It is a string in the file. The stamp can be larger than 2^53, and a
	// reader that holds numbers as floating point would change it.
	Created int64 `json:"created,string"`
	// Boot is the boot ID of the system that the daemon ran in, on a system
	// that has one. A creation stamp counts from the start of the system, so
	// a reader needs this text to tell a daemon of an earlier run from one of
	// this run. It is left out where the writer does not know it.
	Boot string `json:"boot,omitempty"`
	// StartedAt is the time at which the daemon started, for people.
	StartedAt time.Time `json:"started_at"`
	// ControlAddr is the address of the control listener as host:port, such
	// as 127.0.0.1:8765. The host is a loopback IP address.
	ControlAddr string `json:"control_addr"`
	// GatewayAddr is the address of the gateway listener as host:port.
	GatewayAddr string `json:"gateway_addr"`
	// Version is the release version of the daemon.
	Version string `json:"version"`
}

// WriteRunInfo writes the run file of the layout in one step: a reader finds
// the old file or the new file, never a part of either. The folders of the
// layout must exist: call Layout.Ensure first.
func WriteRunInfo(layout config.Layout, info RunInfo) error {
	if err := store.WriteJSON(layout.DaemonFile(), info, runFileMode); err != nil {
		return fmt.Errorf("write the run file: %w", err)
	}
	return nil
}

// ReadRunInfo reads the run file of the layout. When there is no run file,
// the error satisfies errors.Is for ErrNotRunning and for fs.ErrNotExist.
//
// A run file can outlive its daemon: a daemon that is stopped by force does
// not remove it. So a run file alone does not prove that the daemon runs.
//
// A run file of an earlier run of the system gives an error that satisfies
// ErrNotRunning. The content comes back with that error, for a log. A caller
// must not use the address or the token that such a file names.
func ReadRunInfo(layout config.Layout) (RunInfo, error) {
	return readRunInfo(layout, proc.BootID)
}

// readRunInfo is ReadRunInfo with the boot ID as a parameter, so a test can
// give the boot ID of the system. A run file without a boot ID, and a boot ID
// that cannot be read, keep the rule of ReadRunInfo without the boot check.
func readRunInfo(layout config.Layout, bootID func() (string, error)) (RunInfo, error) {
	var info RunInfo
	err := store.ReadJSON(layout.DaemonFile(), &info)
	if errors.Is(err, fs.ErrNotExist) {
		return RunInfo{}, fmt.Errorf("%w: there is no run file: %w", ErrNotRunning, noPath(err))
	}
	if err != nil {
		return RunInfo{}, fmt.Errorf("read the run file: %w", noPath(err))
	}
	if info.Boot == "" {
		return info, nil
	}
	// A boot ID that cannot be read proves nothing, so the rule of today holds.
	if now, err := bootID(); err == nil && now != "" && now != info.Boot {
		return info, fmt.Errorf("%w: the run file is of an earlier run of the system", ErrNotRunning)
	}
	return info, nil
}

// noPath returns the cause of a file error without the path of the file. The
// path often holds the name of the user. errors.Is still finds the cause.
func noPath(err error) error {
	var decode *store.DecodeError
	if errors.As(err, &decode) {
		return decode.Err
	}
	var file *fs.PathError
	if errors.As(err, &file) {
		return file.Err
	}
	return err
}
