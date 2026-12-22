# D1429: A history step leaves the focus and the scroll

Date: 2026-12-22

## Decision

Adds to D127. Back and Forward to the address of an engine open its row. They do not scroll to the engine and do not give it the focus. A link, a typed address and a reload do both.

## Why

The browser restores the scroll of the entry, and the title takes the focus after a step to another page. A second move would take the person away from the place that they return to.

## Rejected

- A mark in the state of the history entry: a reload keeps it, so a reload would not show the engine.
