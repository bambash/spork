# D128: An unreadable password file ends no session

Date: 2026-12-22

## Decision

Adds to D110 and D114. A password file that cannot be read refuses the sessions of other devices and the password sign-in with 503 `state_unreadable`, and it ends no session. A damaged password file still counts as no password.

## Why

A held file must not decide who gets in, and it must not end a session that is still good. A 401 makes the workbench drop a session that is still good. Rejected: the last known password stamp, because a cleared password would still admit a session.
