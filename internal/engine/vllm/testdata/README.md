# Test data of the vLLM adapter

These files are recorded output of a real program and a list of names. Tests read them. Do not
edit them by hand: record a new build and replace the files.

| File | What it is |
|---|---|
| `serve-help-all.txt` | The standard output of `vllm.exe serve --help=all` of the Windows Arm64 port: 318 options in 19 groups. |
| `serve-help.txt` | The standard output of `vllm.exe serve --help`: the plain form, which lists the groups and no option. |
| `envs.txt` | The names of the environment variables that the engine's `envs.py` defines, one for each line. Only the names are kept. |
| `config-*.golden.yaml` | Expected config files for the writer test. Regenerate them with `SPORK_UPDATE_GOLDEN=1 go test ./internal/engine/vllm/ -run Golden`, then read the difference. |

## Source

- Project: vLLM, with the patches of the Windows Arm64 port for RTX Spark.
- Version of the recorded build: `0.32.0+rtx_spark.0.2.1`.
- Licence: Apache License 2.0. The help text and the variable names come from the engine's source
  and are used here under that licence.

## When a new build is recorded

1. Replace `serve-help-all.txt` and `envs.txt`.
2. Run `go test ./internal/engine/vllm/`. `TestEveryRecordedOptionIsSorted` and
   `TestEveryRecordedVariableIsSorted` name each option and variable that no group of `sorting()`
   or rule of `envRules()` names.
3. Read the description of each one in the help text. Put it in the group of its class. An option
   that you leave out stays closed, which is the safe side. An option that you open (class
   `schema` or `free`) can be set by any recipe, so open it only when its value cannot load code,
   open a listener, read a file for a caller, or write a prompt to a log.
