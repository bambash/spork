# D1: One Go module with two executables

Date: 2026-12-18

## Decision

Go, one module, two executables (`spork.exe`, `spork-app.exe`).

## Why

A native Arm64 binary with no runtime to install. The CLI needs a console program and the tray needs a GUI program; Windows does not let one executable be both well.
