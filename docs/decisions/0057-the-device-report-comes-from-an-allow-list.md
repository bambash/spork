# D57: The device report comes from an allow-list

Date: 2026-12-20

## Decision

The device report is Markdown that the daemon writes from an allow-list of facts, for the workbench and `spork report` alike. Spork never sends it: the owner copies it, or opens the GitHub form with the fields in the query of its address, which the browser then sends to GitHub. A value that looks like a path or holds the user name, the host name or the name of the home folder is withheld whole.

## Why

One writer keeps the workbench and the command line the same, and one test proves what the report holds. An allow-list does not pass a field that is added later. A value withheld whole leaves no part of a name. Spork sends nothing about the machine (D11), so the owner reads the text before it leaves the laptop.
