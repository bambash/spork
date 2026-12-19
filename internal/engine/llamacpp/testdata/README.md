# Recorded output of llama-server

Each folder holds what one build of `llama-server.exe` printed when it ran with
`--version` and with `--help`, and with nothing else. The tests of the adapter read
them as fixtures. The text is program output of llama.cpp and of the Unsloth fork of
llama.cpp, both under the MIT licence. It holds no personal data.

| Folder | Project | Build | Target | Files |
|---|---|---|---|---|
| `upstream-b13504` | llama.cpp (ggml-org) | b13504 | Windows on Arm | `help.stdout.txt` (standard output of `--help`), `version.stderr.txt` (standard error of `--version`) |
| `unsloth-b13171` | llama.cpp as built by the Unsloth team | b13171 | Windows on Arm | the same two files |

The line ends are `\n`. A real run on Windows ends its lines with `\r\n`, and the
parser reads both.

## Record a new build

Run the copy with `--version` and with `--help` only, in a folder of its own. Save
standard output of `--help` as `help.stdout.txt` and standard error of `--version` as
`version.stderr.txt`. Add the folder to `recordedBuilds` in `helpers_test.go`.
`TestEveryRecordedOptionIsSorted` then names each option that `classes.go` does not
sort yet.
