# D59: The daily check covers Spork releases

Date: 2026-12-20

## Decision

The daily check also reads the release list of `bambash/spork` and raises `spork_update` for a newer release. It uses the cache, the schedule and the switch `updates.check` of the engine check, and asks nothing in a build without a release version. The meta answer and `spork status` carry the newer release. Spork does not install itself.

## Why

The owner asked for it. One switch keeps D11 simple. A build from source has no release to compare with. A self-update replaces a running program and is out of scope.
