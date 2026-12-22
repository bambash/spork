# D50: Each engine follows one repository

Date: 2026-12-20

## Decision

Each engine follows one repository that the owner sets in `engines.repos.<engine>`: GitHub, or a forge with the release API of Gitea and Forgejo, over HTTPS only. Spork reads the setting at each call. A release is verified only by a key that Spork pins. Spork installs an unverified release only from a repository that the owner accepted from this machine; the acceptance names the repository, so a change asks again. A release without a checksum is never installed. `newer` and the update notice compare only copies of one repository; a copy that Spork did not install compares with the default repository as before. Spork installs releases only and builds nothing from source.

## Why

The owner runs forks and custom builds. A checksum from a release list proves a complete download, not the publisher, so the owner takes that risk once per repository, and a session from the network must not point the installer at other code. The version numbers of two repositories do not order. A build from source needs tools that the machine may lack.
