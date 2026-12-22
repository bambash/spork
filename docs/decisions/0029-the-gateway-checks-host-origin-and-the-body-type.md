# D29: The gateway checks Host, Origin, and the body type

Date: 2026-12-19

## Decision

The gateway checks the `Host` and `Origin` headers and takes JSON bodies only, even when no API key is set.

## Why

A page in the user's browser can reach a loopback port. Without these checks it could run the loaded model.
