# Test excerpts of the advisor

Each file holds the log lines of one cause. The tests read a file, give
its lines to the advisor, and check the cause.

## Where the excerpts come from

The excerpts are **built**, not recorded. Each line follows the patterns
that an engine adapter matches, or the messages that its tests already use.
The model names, sizes, ports and module names are invented.

No excerpt comes from a real log, and no file of a real log was read to make
one. The repository holds no real failure log.

## Replacing them

When a load fails on the reference machine, the owner can replace an excerpt
with a recorded one. Cut every drive letter, user name, host name and folder
name before the excerpt enters the repository. Keep the cause line.

Keep the file name. The test reads it by the code of the cause.
