package winsys

import (
	"math"
	"testing"
)

func TestSessionLockFromFlags(t *testing.T) {
	tests := []struct {
		name  string
		flags int32
		want  SessionLock
	}{
		{"the number for locked", 0, SessionLocked},
		{"the number for unlocked", 1, SessionUnlocked},
		{"the number that Windows documents for a state that is not known", -1, SessionLockUnknown},
		{"a number that Windows does not document", 2, SessionLockUnknown},
		{"the smallest number", math.MinInt32, SessionLockUnknown},
		{"the largest number", math.MaxInt32, SessionLockUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sessionLockFromFlags(tt.flags); got != tt.want {
				t.Errorf("sessionLockFromFlags(%d) = %d, want %d", tt.flags, got, tt.want)
			}
		})
	}
}

// A SessionInfo that no read has filled must not say that the session is
// locked or that it is unlocked.
func TestZeroSessionLockIsUnknown(t *testing.T) {
	var info SessionInfo
	if info.Lock != SessionLockUnknown {
		t.Errorf("the lock state of the zero SessionInfo = %d, want SessionLockUnknown", info.Lock)
	}
	if SessionUnlocked == SessionLocked || SessionUnlocked == SessionLockUnknown || SessionLocked == SessionLockUnknown {
		t.Error("two lock states have the same number")
	}
}

// The numbers are the ones that Microsoft documents for
// WTS_CONNECTSTATE_CLASS. The Windows tests compare them with the constants
// of the Windows package.
func TestSessionConnectStateNumbers(t *testing.T) {
	want := []SessionConnectState{
		SessionActive, SessionConnected, SessionConnectQuery, SessionShadow, SessionDisconnected,
		SessionIdle, SessionListen, SessionReset, SessionDown, SessionInit,
	}
	for number, state := range want {
		if int(state) != number {
			t.Errorf("the state at place %d of the Windows list has the number %d", number, state)
		}
	}
}
