package daemon

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/store"
)

// startError changes only the admin token file that cannot be read. Every other
// error passes unchanged.
func TestStartErrorKeepsOtherErrors(t *testing.T) {
	plain := errors.New("invented failure")
	tests := []struct {
		name string
		err  error
	}{
		{"a daemon error", alreadyRunning("")},
		{"a plain error", plain},
		{"a file of another name that cannot be read", &store.NotReadError{File: filepath.Join("state", "prep.json"), Err: plain}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := startError(tt.err); !errors.Is(got, tt.err) || got.Error() != tt.err.Error() {
				t.Errorf("startError = %v, want the error itself", got)
			}
		})
	}
}

// The admin token file that cannot be read gets its own code and detail.
func TestStartErrorNamesTheAdminTokenFile(t *testing.T) {
	cause := &store.NotReadError{File: filepath.Join("run", "admin.token"), Err: errors.New("invented failure")}
	de := wantCode(t, startError(cause), CodeStateUnreadable)
	if de.Detail["file"] != filepath.Join("run", "admin.token") {
		t.Errorf("detail = %v, want the token file", de.Detail)
	}
	if !errors.Is(de, cause) {
		t.Error("the error does not keep its cause")
	}
}
