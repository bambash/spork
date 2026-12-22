# D62: One lock for the config file

Date: 2026-12-20

## Decision

Every writer of the config file takes one lock across processes: the lock file `config.toml.lock` beside the file. It exists only while a writer holds the lock. A writer that finds the lock held waits up to 5 seconds, then gets `file_busy` and the file stays as it was. A change of the file runs in `config.Update`, which reads and writes under the lock.

## Why

Two writers that each read the file lose one of the two changes. A lock in one process does not stop the CLI or a second daemon.
