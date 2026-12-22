# D106: Prompt progress comes from a build option

Date: 2026-12-21

## Decision

An adapter takes the prompt progress of a build from an option that is newer than the request field. The gateway does not count a progress chunk as the first byte.

## Why

No help text names a request field, and a version number alone does not describe a fork. A build between the two shows no progress, which is safe. A progress chunk is not a token, and the first-token time and the speed on the Usage page come from the first byte.
