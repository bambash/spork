package winsys

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

var (
	procGetLastInputInfo           = user32.NewProc("GetLastInputInfo")
	procGetTickCount               = kernel32.NewProc("GetTickCount")
	procWTSQuerySessionInformation = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory              = wtsapi32.NewProc("WTSFreeMemory")
)

// lastInputInfo is the LASTINPUTINFO structure.
type lastInputInfo struct {
	size uint32
	// time is the tick count of Windows at the last input.
	time uint32
}

// The size of LASTINPUTINFO in the Windows header.
var (
	_ [unsafe.Sizeof(lastInputInfo{}) - 8]struct{}
	_ [8 - unsafe.Sizeof(lastInputInfo{})]struct{}
)

// IdleTime returns the time since the last input of the user in the session
// of the calling process. Input in another session does not count.
//
// Windows keeps the time of the last input as a 32-bit count of milliseconds,
// and IdleTime compares it with the same count, read a moment later. When
// the last input is newer than that reading, which shows as a difference of
// 2^31 milliseconds or more, IdleTime returns 0: the user was active just
// now. Windows documents one way for that to happen: the time of an input is
// not always in step with the clock, because a program can send input with a
// time of its own.
//
// So the result is right for an idle time below 2^31 milliseconds, about 24.9
// days. A session without input for longer reads as 0, or as a time that is
// too short.
func IdleTime() (time.Duration, error) {
	if err := findProcs(procGetLastInputInfo, procGetTickCount); err != nil {
		return 0, fmt.Errorf("read idle time: %w", err)
	}
	info := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	result, _, callErr := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info)))
	if !succeeded(result) {
		return 0, fmt.Errorf("read idle time: GetLastInputInfo: %w", lastError(callErr))
	}
	// The clock is read after the input time, so it is not behind an input
	// that arrives between the two calls. GetTickCount cannot fail.
	now, _, _ := procGetTickCount.Call()
	return ticksBetween(info.time, uint32(now)), nil
}

// Arguments of WTSQuerySessionInformationW.
const (
	// wtsCurrentServerHandle stands for the machine that the process runs
	// on: WTS_CURRENT_SERVER_HANDLE.
	wtsCurrentServerHandle = 0
	// wtsCurrentSession stands for the session of the calling process:
	// WTS_CURRENT_SESSION.
	wtsCurrentSession = 0xFFFFFFFF
	// wtsSessionInfoEx is the value of WTS_INFO_CLASS that asks for a
	// WTSINFOEXW structure.
	wtsSessionInfoEx = 25
)

// sessionInfoExLevel is the one level of WTSINFOEXW that Windows documents.
// At this level the body of the structure is WTSINFOEX_LEVEL1_W.
const sessionInfoExLevel = 1

// The lengths of the three names in WTSINFOEX_LEVEL1_W, in 16-bit characters
// and without the final zero: WINSTATIONNAME_LENGTH, USERNAME_LENGTH and
// DOMAIN_LENGTH in the Windows header.
const (
	winStationNameLength = 32
	userNameLength       = 20
	domainLength         = 17
)

// sessionInfoExRest is the size of the members of WTSINFOEX_LEVEL1_W that
// follow the session flags: the name of the window station, the name of the
// user and the name of the domain, each with its final zero; 4 unused bytes,
// which put the next member at a multiple of 8 bytes; five 64-bit times; and
// six 32-bit counters.
const sessionInfoExRest = 2*(winStationNameLength+1) + 2*(userNameLength+1) + 2*(domainLength+1) + 4 + 5*8 + 6*4

// sessionInfoEx is the WTSINFOEXW structure with the body of level 1, as far
// as this package reads it.
//
// The members after the session flags have no field. Two of them are the
// name of the user and the name of the domain, and no code of this package
// can read a member that has no field. The blank array at the end gives the
// structure its size.
//
// The layout is the same on a 64-bit and on a 32-bit system. The body holds
// 64-bit numbers, and Windows puts such a number at a multiple of 8 bytes on
// both. So the body starts 8 bytes into the structure on both.
type sessionInfoEx struct {
	level        uint32
	_            uint32 // unused bytes before the body
	_            uint32 // SessionId
	sessionState uint32
	sessionFlags int32
	_            [sessionInfoExRest]byte
}

// The size of WTSINFOEXW in the Windows header, and the places of the two
// members that Session reads.
var (
	_ [unsafe.Sizeof(sessionInfoEx{}) - 232]struct{}
	_ [232 - unsafe.Sizeof(sessionInfoEx{})]struct{}

	_ [unsafe.Offsetof(sessionInfoEx{}.sessionState) - 12]struct{}
	_ [12 - unsafe.Offsetof(sessionInfoEx{}.sessionState)]struct{}

	_ [unsafe.Offsetof(sessionInfoEx{}.sessionFlags) - 16]struct{}
	_ [16 - unsafe.Offsetof(sessionInfoEx{}.sessionFlags)]struct{}
)

// Session reads the lock state and the connect state of the session that the
// calling process runs in. The read changes nothing.
//
// Windows gives the lock state as a number: 0 means locked and 1 means
// unlocked. Any other number reads as SessionLockUnknown. Windows documents
// one such number, with all bits set, for a state that it does not know.
// Microsoft documents the two numbers in this order for Windows 8 and later,
// and in the other order for Windows 7 and Windows Server 2008 R2, where Go
// programs do not run. On Windows 11, a test read 1 in a session that was not
// locked. No test has read a locked session, because a test cannot lock one.
//
// The answer is about the session of the process. That is not always the
// session at the screen of the machine:
//   - A process outside the console session gets the state of its own
//     session: a service gets the state of session 0, and a program in a
//     remote session gets the state of that session. The documentation does
//     not say what a session without a user answers. That was not measured.
//   - For a remote session whose client is gone, the documentation gives the
//     connect state SessionDisconnected. It does not say what the lock state
//     is then. That was not measured.
//   - The documentation names a user who has left to the lock screen as an
//     example of SessionDisconnected. So a caller must not expect
//     SessionActive in every locked session. That was not measured.
//
// Microsoft documents that the call fails when the Remote Desktop Services
// service does not run.
func Session() (SessionInfo, error) {
	numbers, err := querySession()
	if err != nil {
		return SessionInfo{}, fmt.Errorf("read session state: %w", err)
	}
	return SessionInfo{
		Lock:    sessionLockFromFlags(numbers.flags),
		Connect: SessionConnectState(numbers.state),
	}, nil
}

// sessionNumbers holds what querySession takes from the answer of Windows.
type sessionNumbers struct {
	// state is the connect state of the session.
	state uint32
	// flags holds the lock state of the session.
	flags int32
	// size is the number of bytes that Windows returned.
	size uint32
}

// querySession reads the connect state and the session flags of the session
// of the calling process.
func querySession() (sessionNumbers, error) {
	if err := findProcs(procWTSQuerySessionInformation, procWTSFreeMemory); err != nil {
		return sessionNumbers{}, err
	}
	// Windows allocates the structure and gives its address.
	var buffer *sessionInfoEx
	var size uint32
	result, _, callErr := procWTSQuerySessionInformation.Call(
		wtsCurrentServerHandle,
		wtsCurrentSession,
		wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&buffer)),
		uintptr(unsafe.Pointer(&size)))
	if buffer != nil {
		// Every path from here gives the memory back to Windows.
		defer freeSessionInfo(buffer)
	}
	if !succeeded(result) {
		return sessionNumbers{}, fmt.Errorf("WTSQuerySessionInformationW: %w", lastError(callErr))
	}
	if buffer == nil {
		return sessionNumbers{}, errors.New("WTSQuerySessionInformationW: Windows returned no structure")
	}
	if uintptr(size) < unsafe.Sizeof(sessionInfoEx{}) {
		return sessionNumbers{}, fmt.Errorf("WTSQuerySessionInformationW: Windows returned %d bytes, and the structure has %d",
			size, unsafe.Sizeof(sessionInfoEx{}))
	}
	if buffer.level != sessionInfoExLevel {
		return sessionNumbers{}, fmt.Errorf("WTSQuerySessionInformationW: Windows returned level %d, and this package reads level %d",
			buffer.level, sessionInfoExLevel)
	}
	// The structure also holds the name of the user and the name of the
	// domain. Only the two numbers below leave it. Never copy, convert,
	// return or log another part of it.
	return sessionNumbers{state: buffer.sessionState, flags: buffer.sessionFlags, size: size}, nil
}

// freeSessionInfo gives a structure that WTSQuerySessionInformationW
// allocated back to Windows. WTSFreeMemory has no result.
func freeSessionInfo(buffer *sessionInfoEx) {
	_, _, _ = procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buffer)))
}
