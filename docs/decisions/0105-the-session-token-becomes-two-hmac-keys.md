# D105: The session token becomes two HMAC keys

Date: 2026-12-21

## Decision

Adds to D30 and D31. A workbench session is a credential for one run of the daemon. The browser turns the session token into two HMAC keys that Web Crypto makes not extractable, keeps them in IndexedDB, and drops the token. The daemon makes a run challenge at each start, in memory only, and gives it with the session proof to a caller that names a session. A credential is the public session ID, a dot, and the access signature of the run and the host. The access key differs from the session proof key, because the ping route signs any challenge with the proof key. Ending every session at each start was not chosen. A tab that is open during the update signs out once.

## Why

A copied token opened the workbench after a stop. Ending every session at each start asks for a sign-in after each restart and update, which is a new step. An ECDSA key pair adds a public key to both sign-in routes, a renewal and a route, and it stops nothing more in this attack.
