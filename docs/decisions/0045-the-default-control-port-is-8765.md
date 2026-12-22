# D45: The default control port is 8765

Date: 2026-12-19

## Decision

The default port of the control listener is 8765. It replaces the 7776 of D3; the gateway default stays 7775.

## Why

The owner chose 8765 as the management port of Spork. A config file that sets control.port keeps its value.
