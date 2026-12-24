# D1643: The line of the converter is shown without a folder

Date: 2026-12-23

## Decision

Adds to D1516. That decision says: "Spork stores the text of the engine only when the text has no
path separator, no quote, no control or non-ASCII character, and at most 160 characters. Otherwise
it stores no text." It covers the text of an engine. The last error line of the converter has its
own rule.

Spork replaces the source folder, the work folder and the converter folder in the line. A path of a
file below one of these folders becomes its path from that folder. A folder is replaced only when a
path ends after it: at the end of the line, or before one of `"`, `'`, `:`, `,`, `;`, `)` or `]`. A
space also ends a path of a file below the folder, unless the next word holds a slash or a backslash.
A space directly after the folder does not end it, because the name of another folder can go on
there. A line that still holds a backslash, a slash that starts a path, or `../`, or that holds a
character outside printable ASCII, is dropped whole. A slash between two names stays, so a relative
path stays. A longer reason is cut to 300 characters. The state file keeps the reason with the job.

An error line is a line that starts with `convert:`, an error of the argument parser, or a line that
names a Python exception, such as the last line of a traceback. When no safe line is left, the job
says the exit code and names the log folder.

## Why

The line is often the only text that says what is wrong with a checkpoint. It can name a file by its
full path, and a full path often holds the name of the user. Spork knows the folders that it gave to
the converter, so it can remove them exactly. It does not know where any other path ends.

## Rejected

- The rule of D1516 for the converter: it drops every line that names a file by its path.
- A general pattern that cuts any path: a folder name can hold a space, so a part can stay.
- The line as it is: it shows folders in the workbench and in the state file.
