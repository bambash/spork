// Package advisor turns a failed engine load into plain words: the cause, one
// next step and one action. It reads the exit class, the failure code, the
// end of the engine log, the launch settings that were sent and a few machine
// facts, and it returns fixed texts.
//
// The package is pure. It does no I/O, reads no clock and keeps no state. The
// caller passes the system and the facts in, and the advice holds no log text,
// no path and no secret.
package advisor
