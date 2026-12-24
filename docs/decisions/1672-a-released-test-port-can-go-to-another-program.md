# D1672: A released test port can go to another program

Date: 2026-12-23

## Decision

Changes D1644 in one point: the statement about Windows in its **Why** does not hold. On Windows, a
released port can be taken by another program within the same test. The test does not keep the port
there.

`TestAPortRangeIsHeldUntilItsRelease` checks the following on each system:

- A held port takes no listener. This check is the same everywhere.
- A released port takes a listener, and then a second listener fails. This check is the same
  everywhere, where the listen works.
- On Linux, a released port takes a listener. A listen that fails is an error.
- On other systems, a listen that fails with the address in use is logged, and the test goes on
  to the next port. Another listen error is an error.

The constant `holdKeepsReleasedPort` gives the system: true on Linux, false elsewhere.

## Why

On Windows on Arm64, CI failed once in `TestAPortRangeIsHeldUntilItsRelease`. A port that the test
had released was taken by another program in the same test. The next run passed. D1644 says that
Windows does not give a released port back soon. That is not true for every run.

On Linux, the hold keeps the port with a socket that has `SO_REUSEADDR` until the test ends. No
other program can take it, so the test can require a listener on each port.

## Rejected

- Keep the strict check on Windows and retry the test: a retry hides a port that another program
  takes, and it does not make the test check what it claims.
- A hold on Windows that keeps the port after the release: it is out of scope for this change.
