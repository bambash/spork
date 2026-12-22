# D1386: An unread admin token stops the start

Date: 2026-12-22

## Decision

Changes D114 and adds to D110. An admin token file that exists and cannot be read stops the start with `state_unreadable`, and Spork writes no new token. A missing token file gets a new token, and a damaged one is replaced, as before. A damaged state file of the fleet that cannot be moved aside also stops the start, and the file stays.

## Why

A new token ends every session and breaks each program that holds the old one, so a file that another program holds for a moment must not cause one. The daemon needs the token before it serves a request. A start with a damaged state file left in its place would write over it at the next save.

## Rejected

- A new token when the file cannot be read: the sessions end, and each program that holds the old token fails, for a file that was only held for a moment.
- A start that reads the token later: until then the daemon can check no admin token.
- A start with the damaged state file left in place: the record of what the file held is lost at the first save.
