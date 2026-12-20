package client

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/bambash/spork/internal/config"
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
func ReadRunInfo(layout config.Layout) (RunInfo, error) {
	var info RunInfo
	err := store.ReadJSON(layout.DaemonFile(), &info)
	if errors.Is(err, fs.ErrNotExist) {
		return RunInfo{}, fmt.Errorf("%w: there is no run file: %w", ErrNotRunning, err)
	}
	if err != nil {
		return RunInfo{}, fmt.Errorf("read the run file: %w", err)
	}
	return info, nil
}
