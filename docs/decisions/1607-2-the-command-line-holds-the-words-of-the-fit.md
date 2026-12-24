# D1607-2: The command line holds the words of the fit

Date: 2026-12-23

## Decision

Adds to D77. The fit API still sends codes only. The command line holds its own copy of the words
of the fit, for the terminal. A test compares each text with the string table of the workbench,
for Windows and for Linux. A text that tells the person to act on the workbench page, or on a tab,
row or section named in it, has its own words in the command line and is marked in the code.

## Why

A person who reads the page and the terminal must see the same label and the same reason. The
command runs without the workbench, so it cannot read the string table at run time.

## Rejected

- The words in the answer of the API: D77 keeps them out, and the page would have two sources.
- One JSON file that both read: every string of the workbench is in one typed table, and the
  fit would leave it.
- Codes only in the terminal: a person cannot read them.
