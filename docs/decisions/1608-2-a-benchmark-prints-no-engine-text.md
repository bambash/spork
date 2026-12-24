# D1608-2: A benchmark prints no engine text

Date: 2026-12-24

## Decision

`spork bench` prints a shape of its own, and not the record of the API. It leaves out the launch
settings, the machine, and the message of a failure. For a failure it prints the stable code and a
text of the command. The **Bench** page shows the message.

## Why

The message can hold words of the engine, and an engine can repeat a part of a request or a path. A
launch setting can hold a private value. The output of a command often goes to a log or an issue. The
device report is the place for these facts, because it withholds private words (D57).

## Rejected

- The whole record with `--json`: a field that is added later would be printed without a review.
- The message with a filter: a filter cannot know every form of a path or a prompt.
