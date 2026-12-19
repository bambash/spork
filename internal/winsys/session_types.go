package winsys

// SessionLock is the lock state of a session.
type SessionLock int

const (
	// SessionLockUnknown means that Windows did not say whether the session
	// is locked.
	SessionLockUnknown SessionLock = iota
	// SessionUnlocked means that the session is not locked.
	SessionUnlocked
	// SessionLocked means that the session is locked.
	SessionLocked
)

// SessionConnectState is the connect state of a session. The numbers are the
// values of WTS_CONNECTSTATE_CLASS, and each comment gives what Microsoft
// documents for the value. Windows can give a number that has no name here.
type SessionConnectState uint32

const (
	// SessionActive means that a user is signed in and actively connected
	// to the machine.
	SessionActive SessionConnectState = 0
	// SessionConnected means that the session is connected to a client.
	SessionConnected SessionConnectState = 1
	// SessionConnectQuery means that the session is in the process of
	// connecting to a client.
	SessionConnectQuery SessionConnectState = 2
	// SessionShadow means that the session shadows another session.
	SessionShadow SessionConnectState = 3
	// SessionDisconnected means that a user is signed in and not actively
	// connected to the machine. Microsoft names a user who has left to the
	// lock screen as an example.
	SessionDisconnected SessionConnectState = 4
	// SessionIdle means that the session waits for a client to connect.
	SessionIdle SessionConnectState = 5
	// SessionListen means that the session listens for a connection. No
	// user is signed in to such a session.
	SessionListen SessionConnectState = 6
	// SessionReset means that the session is being reset.
	SessionReset SessionConnectState = 7
	// SessionDown means that the session is down because of an error.
	SessionDown SessionConnectState = 8
	// SessionInit means that the session is initializing.
	SessionInit SessionConnectState = 9
)

// SessionInfo holds the lock state and the connect state of a session, as
// Windows gives them. What the two mean together, for example for a session
// that is disconnected, is for the caller to decide.
type SessionInfo struct {
	// Lock says whether the session is locked.
	Lock SessionLock
	// Connect is the connect state of the session.
	Connect SessionConnectState
}

// The numbers that Windows gives for the lock state of a session:
// WTS_SESSIONSTATE_LOCK and WTS_SESSIONSTATE_UNLOCK. Microsoft documents that
// Windows 7 and Windows Server 2008 R2 use the two the other way round.
// Programs that Go builds do not run on those two.
const (
	sessionFlagsLocked   = 0
	sessionFlagsUnlocked = 1
)

// sessionLockFromFlags turns the session flags of Windows into a SessionLock.
// Windows documents a third number, all bits set, for a state that is not
// known. Every number that is not one of the two above reads as unknown.
func sessionLockFromFlags(flags int32) SessionLock {
	switch flags {
	case sessionFlagsLocked:
		return SessionLocked
	case sessionFlagsUnlocked:
		return SessionUnlocked
	default:
		return SessionLockUnknown
	}
}
