# D1515-2: A message without a process names no process number

Date: 2026-12-23

## Decision

Changes D1435-3. That decision says that the text of a system error that Spork passes on can name a
process number. When no process that Spork recorded for the instance runs, Spork now removes such
a number from the message. It leaves out the start `stop process N`. It keeps the count of the
processes of a group that still run. It leaves out any other part of the reason that holds a
number. The log keeps the whole error.

The rule of D1435-3 does not change. While a recorded process may still run, the message names the
process and the whole reason as before.

## Why

Each error of a stop starts with the number of the process, so every such message named a process
that had ended. The number can belong to another program by then. Spork cannot tell a process
number from another number in the text of the system.

## Rejected

- The reason left out in every case. It often says what is wrong, such as a group that is not empty.
- Only the known numbers removed. The text can name a process that Spork did not record.
