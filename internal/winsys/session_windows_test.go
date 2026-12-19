package winsys

import (
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The test cannot know when the user gave the last input. It checks that the
// calls work, and that the result is a time that IdleTime can return.
func TestIdleTime(t *testing.T) {
	needHardware(t)

	idle, err := IdleTime()
	if err != nil {
		t.Fatalf("IdleTime: %v", err)
	}
	if idle < 0 || idle >= (1<<31)*time.Millisecond {
		t.Errorf("idle time = %v, want a time from 0 to 2^31 milliseconds", idle)
	}
	t.Logf("idle time: %v", idle)
}

// queryConnectState reads the connect state of the session of the test with
// the information class that Windows has for that one number. Session reads
// the same number from a larger structure.
func queryConnectState(t *testing.T) uint32 {
	t.Helper()
	// The value of WTS_INFO_CLASS that asks for the connect state.
	const wtsConnectState = 8
	if err := findProcs(procWTSQuerySessionInformation, procWTSFreeMemory); err != nil {
		t.Fatalf("find the session calls: %v", err)
	}
	var buffer *uint32
	var size uint32
	result, _, callErr := procWTSQuerySessionInformation.Call(
		wtsCurrentServerHandle,
		wtsCurrentSession,
		wtsConnectState,
		uintptr(unsafe.Pointer(&buffer)),
		uintptr(unsafe.Pointer(&size)))
	if buffer != nil {
		defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buffer)))
	}
	if !succeeded(result) {
		t.Fatalf("WTSQuerySessionInformationW for the connect state: %v", callErr)
	}
	if buffer == nil || size < 4 {
		t.Fatalf("WTSQuerySessionInformationW for the connect state returned %d bytes, want 4", size)
	}
	return *buffer
}

// inputDesktopOpens reports whether the test can open the desktop that gets
// the input of the user. Windows refuses that while it shows the lock screen
// or another secure desktop, because a program of a user has no access to
// those. The open is a read: the handle is closed at once, and the test does
// not switch to the desktop.
func inputDesktopOpens(t *testing.T) (bool, error) {
	t.Helper()
	// The access right DESKTOP_READOBJECTS.
	const desktopReadObjects = 0x0001
	open := user32.NewProc("OpenInputDesktop")
	closeDesktop := user32.NewProc("CloseDesktop")
	if err := findProcs(open, closeDesktop); err != nil {
		t.Fatalf("find the desktop calls: %v", err)
	}
	// The arguments: no flags, a handle that child processes do not inherit,
	// and the access right.
	desktop, _, openErr := open.Call(0, 0, desktopReadObjects)
	if desktop == 0 {
		return false, openErr
	}
	if err := callBool(closeDesktop, desktop); err != nil {
		t.Errorf("CloseDesktop: %v", err)
	}
	return true, nil
}

// The test only reads. It logs numbers and no name: the structure that
// Windows returns also holds the name of the user, and no code reads it.
func TestSession(t *testing.T) {
	needHardware(t)

	connectBefore := queryConnectState(t)
	numbers, err := querySession()
	if err != nil {
		t.Fatalf("read the session numbers: %v", err)
	}
	connectAfter := queryConnectState(t)

	// Windows returns the structure as its header defines it. Another size
	// means that the layout in this package is wrong.
	if uintptr(numbers.size) != unsafe.Sizeof(sessionInfoEx{}) {
		t.Errorf("Windows returned %d bytes, and the structure in this package has %d",
			numbers.size, unsafe.Sizeof(sessionInfoEx{}))
	}
	t.Logf("session information: %d bytes, connect state %d, session flags %d", numbers.size, numbers.state, numbers.flags)

	// The connect state has an information class of its own. When the state
	// did not change during the test, the number in the structure must be
	// that number, which shows that the member is read at the right place.
	if connectBefore == connectAfter && numbers.state != connectBefore {
		t.Errorf("connect state in the structure = %d, and the connect state that Windows gives by itself = %d",
			numbers.state, connectBefore)
	}

	info, err := Session()
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	lockNames := map[SessionLock]string{
		SessionLockUnknown: "unknown",
		SessionUnlocked:    "unlocked",
		SessionLocked:      "locked",
	}
	t.Logf("session: lock state %s, connect state %d", lockNames[info.Lock], info.Connect)

	// The user can have locked the session, so the test cannot demand a lock
	// state. But a session whose input desktop a program of the user can
	// open is not locked. That is the check that the two numbers of the lock
	// state are not the wrong way round.
	opened, openErr := inputDesktopOpens(t)
	switch {
	case !opened:
		t.Logf("the input desktop does not open (%v): the session can be locked, so the lock state is not checked", openErr)
	case info.Connect != SessionActive:
		t.Logf("the input desktop opens and the session is not active: the lock state is not checked")
	case info.Lock != SessionUnlocked:
		t.Errorf("the input desktop opens, so the session is not locked, and Session gives the lock state %q (session flags %d)",
			lockNames[info.Lock], numbers.flags)
	default:
		t.Logf("the input desktop opens, so the session is not locked: session flags %d mean unlocked", numbers.flags)
	}
}

func TestSessionConstantsMatchWindows(t *testing.T) {
	tests := []struct {
		name      string
		got, want uint32
	}{
		{"SessionActive", uint32(SessionActive), windows.WTSActive},
		{"SessionConnected", uint32(SessionConnected), windows.WTSConnected},
		{"SessionConnectQuery", uint32(SessionConnectQuery), windows.WTSConnectQuery},
		{"SessionShadow", uint32(SessionShadow), windows.WTSShadow},
		{"SessionDisconnected", uint32(SessionDisconnected), windows.WTSDisconnected},
		{"SessionIdle", uint32(SessionIdle), windows.WTSIdle},
		{"SessionListen", uint32(SessionListen), windows.WTSListen},
		{"SessionReset", uint32(SessionReset), windows.WTSReset},
		{"SessionDown", uint32(SessionDown), windows.WTSDown},
		{"SessionInit", uint32(SessionInit), windows.WTSInit},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
}
