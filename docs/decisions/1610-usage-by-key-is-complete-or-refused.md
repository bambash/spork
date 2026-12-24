# D1610: Usage by key is complete, or refused

Date: 2026-12-24

## Decision

`spork usage --by key` adds up the request log. It compares the log with the usage history, for each
hour and model of the span. When the log lacks a request that the history counts, the command prints
no totals and ends with 1 and `usage_log_short`. The message names a shorter span that is complete,
when there is one.

`spork usage` uses the rules of the Usage page: whole hours, and a reply speed that is the sum of the
decode tokens divided by the sum of the decode seconds.

A span that starts before the first day that the history keeps starts at that day, at midnight UTC, for
both values of `--by`. The requests before that day are in no total.

## Why

The usage history counts every request and holds no key. The request log names the key, and it holds
the last 500 requests since Spork started. A sum over a part of the span looks like a whole sum, and
a person who shares a machine would trust it.

## Rejected

- A partial sum with a warning: a script reads the numbers and not the warning.
- A comparison of the oldest entry of the log with the start of the span: it does not see a restart.
- The key in the usage history: it changes the saved record, which is a change of its own.
