# D31: The daemon proves that it knows a token

Date: 2026-12-19

## Decision

The daemon proves that it knows a token before a caller sends that token: the admin token to the Go client on every new connection, the session to the workbench. The run file's process identity is not used for this.

## Why

After a crash the run file can name a port that another program has taken. A live process with the right ID and creation time does not prove who holds the port, and the look at the process and the connection are two steps. Only a proof over the token ties the answer to the daemon.
