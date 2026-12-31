# Command reference

This page lists every command of `spork`, its flags, its exit codes, and every setting.

`spork --help` lists the commands. `spork <command> --help` describes one. Every command takes
`-h` and `--help`.

## Commands

The commands, in the order that `spork --help` lists them:

| Command | What it does |
|---|---|
| `spork bench MODEL [--recipe NAME] [--json] [--replace] [--replace-pinned]` | Run a benchmark of a model, and print the time to the first token and the speeds. The command loads the model first when it is not loaded. Ctrl+C cancels the benchmark. Spork must be running. See **Run a benchmark from the terminal**. |
| `spork bench list [--json]` | List the benchmark that runs and the saved ones, with their IDs. Spork must be running. |
| `spork cert show [--json]` | Show two fingerprints: the one of the certificate authority of Spork, which a device shows when it installs the authority, and the one of the workbench certificate, which the browser warning shows. It also shows their end dates, the addresses that the workbench certificate names, and the `https://` addresses while the workbench is on the network now. It needs no running Spork. |
| `spork cert export <file> [--force]` | Write the certificate of the authority to a file, to install on another device. The file holds no key. It refuses a path inside the `run` folder. An existing file stays, unless you pass `--force`. |
| `spork completion SHELL` | Print the completion script for `bash`, `zsh`, `fish`, or `powershell`. Spork edits no profile and writes no file. See **Shell completion**. |
| `spork config` | Show and change the settings. The `config` commands read and write the config file, and work while Spork is stopped. |
| `spork config get <key>` | Print the value of one setting. A list prints one entry on each line. |
| `spork config path` | Print the path of the config file. The file does not have to exist. |
| `spork config set <key> <value>...` | Change one setting and write the config file. See the rules under the table. |
| `spork config show [--json]` | Print every setting and its value, and the problems of the file. |
| `spork doctor` | Run the checks and print the findings and the grade. Works while Spork is stopped. |
| `spork downloads [--all] [--json]` | List the downloads that run, wait, are paused, or failed. `--all` adds the finished and the cancelled ones. Spork must be running. |
| `spork downloads pause ID`, `resume ID`, `retry ID` | Pause, resume, or retry one download. Spork must be running. |
| `spork downloads cancel ID [--remove-files]` | Cancel one download. The files that arrived stay, unless you pass `--remove-files`. Spork must be running. |
| `spork engines cancel ENGINE` | Cancel the install of an engine that runs. Spork must be running. |
| `spork engines check ENGINE VERSION [--json]` | Check a copy of an engine again, and say whether it can run. Spork must be running. |
| `spork engines default ENGINE VERSION` | Make a copy of an engine the default. Spork must be running. |
| `spork engines install ENGINE [VERSION] [--yes] [--no-wait] [--json]` | Install a release beside the copies that you have. Without `VERSION`, it installs the newest release. Spork must be running. |
| `spork engines list [--json]` | List the engines, their copies, the default copy, and a newer release that Spork knows of. It does not ask the publisher. Spork must be running. |
| `spork engines rm ENGINE VERSION [--yes]` | Remove a copy of an engine from Spork, after a preview. Spork must be running. |
| `spork engines update ENGINE [--yes] [--no-wait] [--json]` | Install the newest release and make it the default. When that release is installed already, the command only makes it the default. Spork must be running. |
| `spork fit MODEL [--recipe NAME] [--details] [--json]` | Say whether a model fits this machine before a load, and which model a load unloads. The command loads nothing. See **Check the fit from the terminal**. |
| `spork fit --all [--json]` | Show the fit label of every installed model. |
| `spork help [command]` | Print the help of a command. |
| `spork keys` | List, create, and revoke the API keys of the gateway. The `keys` commands work whether Spork runs or not. |
| `spork keys create NAME [--scope SCOPE]` | Create an API key and print its value once. |
| `spork keys list` | List the API keys: ID, name, scope, creation time, and last use. If Spork cannot read `state\keys-used.json`, it prints a warning, and the last use shows `never`. |
| `spork keys revoke ID` | Revoke an API key. Requests with it are refused at once. |
| `spork launch TOOL [--model MODEL] [-- ARGS...]` | Start a coding agent with the model that Spork serves. `TOOL` is `claude-code`, `codex`, `opencode`, `pi`, `openclaw`, or `hermes`. |
| `spork load MODEL [--recipe NAME] [--pin] [--no-wait] [--json] [--replace] [--replace-pinned]` | Load a model and wait until Spork serves it. `--recipe` loads the model with a recipe. `--pin` keeps the model loaded. `--no-wait` returns at once. `--replace` unloads the loaded model first, after its replies end. `--replace-pinned` does the same for a pinned model. |
| `spork logs MODEL [-n LINES] [-f] [--json]` | Print the last lines of the engine log of the newest instance of a model. `-f` keeps printing the new lines until the instance ends. |
| `spork models list [--json]` | List the installed models: the ID, the name, the size, the engine, the memory fit, and the state. Spork must be running. |
| `spork models rm MODEL [--yes]` | Delete a model of the main models folder, after a preview. Spork must be running. |
| `spork notifications [--all] [--json]` | List the unread notifications, the newest first. `--all` adds the read ones. The command marks nothing as read. Spork must be running. |
| `spork notifications dismiss ID` | Dismiss a notification. It leaves the list for good. Spork must be running. |
| `spork notifications read ID \| --all` | Mark a notification as read, or every one. Spork must be running. |
| `spork open` | Open the workbench in the default browser, signed in. Starts Spork first when it is not running. |
| `spork password clear` | Clear the workbench password. Sign-in from other devices is then off. |
| `spork password set [--stdin]` | Set the workbench password for sign-in from other devices. It asks twice and shows nothing. |
| `spork ps [--all] [--json \| --watch]` | List the models that Spork runs: the state, the time since ready, the recipe, and whether the model is pinned. `--all` adds the instances that ended. An instance whose unload Spork cannot confirm is listed without `--all`. `--watch` keeps the list on the screen and updates it until Ctrl+C. |
| `spork pull [MODEL] [--choice CHOICE] [--yes] [--no-wait] [--json]` | Download a model into the main models folder, and wait until it is installed. `MODEL` is a name of the catalog, or a Hugging Face repository as `owner/name`. Without `MODEL`, in a terminal, the command lists the recommended models and asks for a number. Spork must be running. |
| `spork recipes list MODEL [--json]` | List the recipes of a model, with the names of their settings. Spork must be running. |
| `spork recipes rm MODEL NAME [--yes]` | Delete a recipe, after a preview. Spork must be running. |
| `spork recipes set MODEL NAME [KEY=VALUE...] [--from-current] [--json]` | Save launch settings as a recipe. `--from-current` starts from the settings that a load without a recipe uses now. Spork must be running. |
| `spork recipes show MODEL NAME [--json]` | Print the launch settings of a recipe. Spork must be running. |
| `spork report [--run ID]... [--json]` | Print a device report of this machine and its benchmark results, in Markdown. A result from another machine is marked. Spork must be running. Spork sends the report nowhere. |
| `spork restart [--wait DURATION \| --now]` | Stop Spork and start it again in the background. Loaded models keep running. |
| `spork run MODEL [--recipe NAME] [PROMPT...]` | Chat with a model from the terminal. The command loads the model first when it is not loaded. Without a prompt, in a terminal, it starts a session. |
| `spork serve [--demo] [--control-port PORT] [--gateway-port PORT]` | Run Spork in the terminal, with its log on the screen. Ctrl+C stops it. |
| `spork start` | Start Spork in the background and wait until it answers. |
| `spork status [--json]` | Show whether Spork runs, its addresses, its version, its uptime, and a newer release of Spork that the daemon knows of. In network mode, it lists each `https://` address under **Network**, and the fingerprint of the authority under **Certificate**. With `--json`, the keys `newer_version` and `newer_url` hold that release, or are empty. It shows the number of unread notifications when there are some. With `--json`, the key `unread_notifications` holds that number, or `null` when Spork did not give it. |
| `spork stop [--engines] [--wait DURATION \| --now]` | Stop Spork. Loaded models keep running unless you pass `--engines`. |
| `spork top [--once] [--json]` | Show the memory of the machine and the loaded model on one screen, renewed about once a second, until Ctrl+C. See **Watch the machine from the terminal**. Spork must be running. |
| `spork unload MODEL \| --all [--no-wait] [--json]` | Unload a model, or every loaded model. The command waits until the model stops, unless you pass `--no-wait`. The command also tries again an unload that Spork could not confirm. |
| `spork usage [--since DURATION] [--by model\|key] [--json]` | Show the requests, the errors, the tokens, and the reply speed, by model or by API key. The default is the last 24 hours by model. Spork must be running. See **See the usage from the terminal**. |
| `spork usage requests [-n COUNT] [--json]` | Show the last requests, newest first. Spork must be running. |
| `spork version [--json]` | Print the version of this build. When the daemon runs and knows of a newer release of Spork, a second line on standard error names it. |

The rules of `spork config set`:

- A value that Spork cannot run with changes nothing.
- A list takes one value for each entry.
- An empty value, `""`, clears a list.

### Serve models from the terminal

```
spork load demo-mirepoix-9b --pin
spork ps
spork logs demo-mirepoix-9b -f
spork run demo-mirepoix-9b
echo "Name three herbs." | spork run demo-mirepoix-9b
spork unload --all
```

- `MODEL` is one of these names. The first row that fits wins:

  | Name | Where Spork shows it |
  |---|---|
  | Model ID | **MODEL** in `spork ps` and `spork models list` |
  | Served name or short name | **SERVED AS** in `spork ps`, and **Short name** on the **Models** page |
  | Display name, in upper or lower case | **NAME** in `spork models list` |
  | The start of the ID or the display name, when one model fits | |

- When two models share a served name, the name means the one that is loaded. When neither or both are loaded, the command changes nothing, lists the models, and exits with 5 and `[model_ambiguous]`. Pass the model ID.
- When the name is the served name of one model and the short name of another, the command refuses, also when one of them is loaded.
- A draft model for speculative decoding fits `MODEL` only by its full ID, unless it is loaded, and shell completion leaves it out. `load` and `run` refuse a draft with `[model_is_draft]`, because a draft runs only beside another model.
- `load` refuses a model whose architecture the engine does not know, with `[model_not_supported]`. Update the engine. To try the load, pass `--ignore-unsupported`.
- `load` refuses while another model is loaded. Run `spork unload` first, or pass `--replace`.
- `--replace` and `--replace-pinned` apply to `spork load` and `spork bench`. `spork run` has no replace flag.
- `--recipe NAME` loads the model with that recipe. `MODEL:NAME` does the same for `load` and `run`. When you name a recipe in both ways, the command exits with 2.
- `load` and `run` without a recipe take the model as it is loaded, with any recipe.
- When the model is loaded with other settings than the recipe, `load --recipe` and `run --recipe` refuse with `[busy]`. `load` takes `--replace` to load the model again with the recipe. With `run`, unload the model first, or run `spork load MODEL --recipe NAME --replace`.
- A recipe that the model does not have ends the command with 6 and `[recipe_not_found]`. The message lists the saved recipes, and Spork loads and unloads nothing.
- For `run`, put `--recipe NAME` before `MODEL` or directly after it. Any later word is part of the prompt.
- When another client loads the model with other settings during a chat, the next turn asks for the recipe again. With load on demand on, Spork loads the recipe and unloads the other settings. With load on demand off, the turn fails.
- `unload` names only the model that you pass. A prefix of a loaded model stops nothing when the library holds the name exactly.
- For a model that has no instance, `logs` prints one line on standard error and exits with 5. The line ends with `[no_instance]`, and standard output stays empty, also with `--json`.
- `logs` prints the lines of the engine. It writes them nowhere else.
- Ctrl+C during a wait ends the wait. The load or unload goes on, and `spork unload` stops a load.
- The one exception: Ctrl+C during the wait of a `load --replace` that this command sent cancels that load, if Spork has not begun to unload the loaded model. After that, Spork goes on loading the new model.
- In every other case, `load` and `run` ask Spork once how far the load is before they end, for up to 2 seconds. They do not ask for a load that is already stopping.
- Ctrl+C during `logs -f` ends the command with 130. The model keeps running.
- `run` keeps the model loaded when it leaves. It writes no chat to disk.
- `run` prints the reply on standard output. It does not print the thinking of a model.
- Ctrl+C during a reply stops the reply. The model stays loaded, and a session goes on. Ctrl+C at the prompt ends the session.
- `run` writes a control character in a reply as a visible escape, such as `\u001b`.
- With the null device as input, `spork run MODEL` without a prompt ends with 2.
- `run` limits a line of input to 1 MiB. A longer line is refused, and the session goes on.
- `run` joins PROMPT and piped input with a blank line. Piped input is the whole prompt when no PROMPT is given.
- `run` stops a reply that holds more than 1 MiB of thinking, or more than 8 MiB of text.

`run` takes one of two input modes:

| Input | Mode |
|---|---|
| A terminal, and no prompt | A session. Type `/clear` to start again, and `/exit` to leave. |
| Prompt words, or piped input | One reply. The command ends after the reply. |

- Results go to standard output. Progress, notes, and errors go to standard error.
- With `--json`, standard output holds one JSON document, and the human text moves to standard error.
- Every error keeps its code in brackets.
- With `--json`, a failed command still prints the entry of the instance on standard output, when one exists.

`spork load` prints this while the model loads, on standard error. Each change of state gets its own line.

```
Loading Sourdough 7B: 42% loading tensors
Loading Sourdough 7B: 97% loading tensors
```

When the model is ready, `spork load` prints this on standard output.
The command shows the load time only if it starts the load.

```
Sourdough 7B is ready. Clients call it as sourdough-7b. It loaded in 12.4 s.
Pinned: Spork does not unload it by itself.
```

A load that fails prints its cause and its next step on standard error, and exits with 7.
The last line names the command that shows the engine log.

```
spork: Sourdough 7B did not load. [engine_exited]
  Cause: The engine ran out of memory while it loaded the model.
  Next step: Lower the context length in the launch settings, then load again.
  The engine log: spork logs sourdough-7b
```

`spork logs` prints the last 200 lines of the engine log by default. A model that failed to
load prints the last lines that Spork kept for the failure.

```
sourdough-7b engine line 41: out of memory while it allocates the context
```

With `-f`, `spork logs` prints the lines that are new, and ends with 0 when the instance ends.
The command prints `... lines skipped ...` on standard error when the engine writes more lines
between two reads than Spork keeps.

`spork ps` prints one line for each instance, with a header. It shows `?` in the `PINNED` column when the policy cannot be read.

```
MODEL         SERVED AS     ENGINE  STATE  UP   PINNED  INSTANCE
sourdough-7b  sourdough-7b  Basalt  ready  12m  yes     i-k3v9x2ab
```

When a listed model has a recipe, the table has a `RECIPE` column. With `--json`, each entry has the key `recipe`, which is `null` for a load without a recipe.

`spork ps --watch` keeps the list on the screen:

- The list changes when Spork loads, swaps, or unloads a model, and when you change a pin.
- A load that fails leaves the list. Pass `--all` to keep it on the screen.
- A narrow window cuts the right side of the table. A short window cuts the bottom of the list.
- Ctrl+C ends the view with 130. The models keep running.
- When Spork stops, the view ends with 3.
- When Spork does not answer, the view says so and tries again.
- The view needs a terminal. In a pipe or with `--json`, the command ends with 2.
- A terminal that cannot redraw a screen prints the list once. One line on standard error says why.

After a restart, Spork can fail to read the key file of a loaded model. The state is then `starting`, and a line under the table says why:

```
MODEL         SERVED AS     ENGINE  STATE     UP   PINNED  INSTANCE
sourdough-7b  sourdough-7b  Basalt  starting  1m   -       i-k3v9x2ab
Sourdough 7B: Spork cannot read the key file of this engine, so it sends the engine no requests. The engine keeps running. Spork tries again every 2 seconds.
```

- With `--json`, the entry of such a model holds the reason as `detail`. The key is left out for every other model.
- `spork load` and `spork run` show the same reason when the wait ends for such a model.

When Spork cannot confirm an unload, the `STATE` column of `spork ps` says so:

| State | Meaning |
|---|---|
| `stopped (unload not confirmed)` | Spork stopped the model, and cannot confirm that its engine ended. |
| `stopped (unload runs again)` | Spork stopped the model, and tries the unload again now. |
| `failed (CODE, unload not confirmed)` | The model failed, and Spork cannot confirm that its engine ended. `CODE` is the failure code, such as `load_failed` or `engine_exited`. |
| `failed (CODE, unload runs again)` | The model failed, and Spork tries the unload again now. |

A failure that has no code shows only the note, as in `failed (unload not confirmed)`.

From version 0.7.0, with Basalt, the `STATE` column shows whether the engine of a loaded model runs after it failed during a request. Other engines keep `ready`:

| State | Meaning |
|---|---|
| `ready (engine stopped)` | The engine does not run. The next request starts it, and waits for the whole load. |
| `ready (engine starts again)` | The engine loads the model again for a request. |

`spork unload` prints one line for each model that it unloads. A model with replies in flight gets one line on standard error before the stop.

```
Unloaded Sourdough 7B.
Sourdough 7B stays pinned for its next load.
```

With `--json`, `spork unload` prints `{"unloaded": [...]}`. Each entry holds the fields of `spork ps --json` and an `outcome`: `stopped`, `requested`, `gone`, `interrupted`, `failed`, or `daemon_stopped`. An entry with `failed` also holds `error`.

### Watch the machine from the terminal

```
spork top
spork top --once
```

The command shows one screen:

```
At 12:00:00. Press Ctrl+C to stop.

MEMORY            IN USE   FREE     TOTAL
GPU memory share  62.1 GB  17.9 GB  80 GB
Windows RAM       21.3 GB  18.4 GB  39.7 GB
The CPU and the GPU share one memory.

MODEL         STATE  RECIPE  PINNED  IN FLIGHT  LAST SPEED
Sourdough 7B  ready  long    yes     2          41.3 tok/s
```

- The memory numbers are the last sample of Spork, which takes one every 2 seconds. A `-` means that there is no reading.
- `IN FLIGHT` counts the requests that the model answers now.
- `LAST SPEED` is the speed of the newest reply of the loaded model that has a speed, in tokens per second. A reply that is not a stream, a reply whose first token is a tool call, and a reply with fewer than two output tokens have none. `-` means that the request log holds no reply of the model with a speed since the model was ready.
- During a model swap, the table can show two models: the one that waits or loads, and the one that unloads.
- In a narrow terminal, the model table drops `PINNED`, `RECIPE`, `LAST SPEED`, and `IN FLIGHT`, in this order. The memory table drops `TOTAL`, and then `FREE`.
- With `--once`, or when the output is not a terminal and `--json` is not set, the command prints one frame and ends. A pipe gets no control codes.
- With `--json`, each frame is one line of JSON, also in a pipe. Sizes are in bytes, times are in RFC 3339, and a value without a reading is `null`.
- The view only reads. It shows no prompt, no reply, and no name of an API key.
- Ctrl+C ends the view with 130, and prints nothing. When Spork stops, the command says so and ends with 3.

### Check the fit from the terminal

```
spork fit sourdough-7b
spork fit sourdough-7b --recipe long
spork fit --all
```

The command prints the verdict of Spork, the limits with their numbers, and the launch settings of the load:

```
Sourdough 7B: Fits
Fits this machine with these settings.
Model size: 4.1 GB
Context checked: 32,768 tokens
Spork uses the lowest free memory of the last minute.

LIMIT                STATUS  NEEDS   OF
GPU memory           Passes  6.2 GB  80 GB
Free RAM of Windows  Passes  2.1 GB  18.4 GB

SETTING      VALUE  FROM
max-context  32768  full context of the model
```

- The labels are the ones of the **Models** page. [Check the memory fit](serving.md#check-the-memory-fit) explains them.
- `MODEL:NAME` checks the recipe `NAME`, as `--recipe NAME` does.
- `fit` completes the model IDs of the library, as `load` does.
- While a model is loaded, Spork uses the memory readings from before that load. The command names the loaded model that a load would unload.
- A model that will not fit is refused as a replacement, so the loaded model stays. The command then says only which model is loaded.
- `--details` adds the parts of each limit and the source of each number: measured, engine rule, from the settings, or estimate.
- After a start or an unload, Spork needs a new memory reading. The command waits for it for up to 15 seconds.
- With `--json`, `label` is `fits`, `streams_from_disk`, `tight`, `will_not_fit`, or `null`. Sizes are in bytes.
- With `--json`, `unloads` is `true` when a load would have to unload the loaded model. For a model that will not fit, Spork refuses that load, so the loaded model stays.
- A model that will not fit ends the command with 8. **Tight** ends it with 0, unless the engine does not support the model. With `--all`, read the labels.
- A model that the engine does not support ends the command with 6 and `[model_not_supported]`, whatever the label says.
- With `--json`, every model has the key `unsupported`. It is `true` for such a model.
- With `--all`, a line below the table names the model, and the command still ends with 0.
- When Spork has no verdict, the command ends with 1, and the message ends with the code of the reason.

### Manage recipes from the terminal

```
spork recipes set sourdough-7b long --from-current max-context=32768
spork load sourdough-7b --recipe long
spork recipes list sourdough-7b
spork recipes show sourdough-7b long
spork recipes rm sourdough-7b long
```

`set` prints the recipe that it saved:

```
Saved the recipe "long" of Sourdough 7B.

SETTING              VALUE
max-context          32768
resident-budget-gib  8

Load it with spork load sourdough-7b --recipe long.
```

`list` prints the names of the settings of each recipe:

```
RECIPE  SETTINGS
long    max-context, resident-budget-gib
short   max-context
```

`show` prints their values:

```
SETTING              VALUE
max-context          32768
resident-budget-gib  8
```

- A recipe is a named set of launch settings of one model. [Choose launch settings in a request](serving.md#choose-launch-settings-in-a-request) explains it.
- `MODEL` takes the same names as `spork load`.
- `list` prints the names of the settings. `show` prints their values.
- `rm` asks you to type `delete`. Without a terminal, it needs `--yes`.
- A model that is loaded with a recipe stays loaded after `rm`.
- `--from-current` copies every setting that a load without a recipe uses now, such as the RAM cap that Spork proposes. Each `KEY=VALUE` changes one setting.
- Without `--from-current`, the recipe holds only the settings that you name. A recipe with the same name is replaced as a whole.
- `KEY` is the name of a launch setting, such as `max-context`. Spork refuses a setting or a value that the engine does not take, with `[option_value_invalid]`.
- When Spork proposes a RAM cap for the model on this machine and the recipe holds none, `set` prints a caution on standard error. It still saves the recipe.
- `show` and `set` print the values of the settings.

### List and download models

Run `spork models list` to see the installed models:

```
MODEL                      NAME       SIZE    ENGINE  FIT    STATE
basalt-tern-9b-1a2b3c4d    Tern 9B    1.9 GB  basalt  Fits   ready
basalt-plover-3b-5e6f7a8b  Plover 3B  954 MB  basalt  Tight  loading
```

Run `spork pull` in a terminal to choose a model. The command lists the recommended models, which are the ones that **Setup** offers. Type a number, and then `y` to download it:

```
Recommended models:

  1  Tern 9B Q4_K_M  18 GB  Fits
  2  Plover 3B Q8_0  2 GB   Tight

Type a number, or press Enter to stop:
```

After the number, the command prints the plan and asks once more:

```
Model:       Plover 3B Q8_0
Repository:  example/Plover-3B-Basalt
Download:    2 GB
Free space:  212 GB
Download it? [y/N]
```

Run `spork pull example/Tern-9B-Basalt` to download a repository. When the repository has more than one choice, the command lists them. Pass `--choice` with the ID, the label, or the quantization to skip the list:

```
Choices of example/Tern-9B-Basalt:

  1  Tern 9B Q4   gguf:tern-9b.Q4.gguf  5 GB
  2  Tern 9B Q8   gguf:tern-9b.Q8.gguf  9 GB
  3  Tern.basalt  pack:tern-9b.basalt   18 GB

Type a number, or press Enter to stop:
```

Run `spork downloads` to see the downloads that run, wait, are paused, or failed:

```
ID          MODEL                                STATE              DONE  SIZE    SPEED
d-1a2b3c4d  example/Tern-9B-Basalt, Tern.basalt  running            42%   100 GB  89 MB/s
d-5e6f7a8b  example/Plover-3B, Plover.basalt     failed (no_space)  50%   2 GB    -
d-5e6f7a8b: The models folder ran out of free space during the download. The files that arrived stay. Make room, then retry. Go on with spork downloads retry d-5e6f7a8b.
```

- `FIT` shows the label of the **Models** page. `-` means that Spork has no label, such as before it has checked the engine. [Check the fit from the terminal](#check-the-fit-from-the-terminal) explains the labels.
- `STATE` is `not loaded`, or the state that `spork ps` shows.
- With `--json`, `fit` holds `label`, or `unavailable` with the reason. No entry holds the path of a model.
- Without `MODEL`, `spork pull` lists at most four models. Enter stops the list, and nothing downloads. The list marks a model that is larger than the free space.
- Without a terminal, `spork pull MODEL` needs `--yes`. Without it, the command ends with `[confirm_needed]` and downloads nothing. The null device is not a terminal.
- With the null device as input, `spork pull` without `MODEL` ends with 2.
- With `--yes`, a repository with several choices ends with `[choice_needed]`. Pass `--choice` to name one.
- A second `spork pull` of the same model waits for the download that runs.
- Spork refuses a download that leaves less than 2 GB free, with `[hub_no_space]`.
- Ctrl+C ends the wait of `spork pull`. The download goes on. See it with `spork downloads`.
- From version 0.8.0, you can use `spork models list`, `spork downloads`, and `spork pull`.
- The command takes no Hugging Face token. Spork reads it as [Search Hugging Face](models.md#search-hugging-face) says.
- Demo mode has no downloads.

A download that needs a next step:

| State | Next step |
|---|---|
| `paused` | `spork downloads resume ID` |
| `failed` | `spork downloads retry ID` |
| `cancelled` | `spork downloads retry ID`, or `spork downloads cancel ID --remove-files` to remove its files |

### Manage engines from the terminal

From version 0.8.0, you can use `spork engines`. The commands need a running Spork, and they start nothing.

```
spork engines list
spork engines install basalt
spork engines update basalt
spork engines default basalt 0.10.0
spork engines check basalt 0.10.0
spork engines rm basalt 0.9.0
```

- `ENGINE` is an engine ID, such as `basalt`, `llamacpp`, or `vllm`. The name of an engine also works, without regard to case.
- For `install`, `VERSION` is the version of a release. For `default`, `check`, and `rm`, `VERSION` is a version, or the ID of a copy, as `spork engines list` shows them.
- Before an install that can download NVIDIA libraries, the command prints the license notice and its link on standard error. The notice needs no answer.
- The command asks before it installs a release that Spork cannot verify, and before it installs vLLM. `--yes` answers the question.
- When the command has to ask, and it has no terminal and no `--yes`, it ends with `[confirm_needed]` and installs nothing.
- `--yes` does not accept a repository that is not accepted. The command refuses that install and prints the `spork config set` command that accepts the repository. See [The repository that an engine follows](engines.md#the-repository-that-an-engine-follows).
- If an install of the engine runs already, the command waits for it. If you name a `VERSION`, the versions must match.
- For `update`, the running install must also make the new copy the default. Otherwise, the command refuses with `[engine_install_running]`. When Spork knows a newer release than the one of that install, the command says so.
- Ctrl+C during the wait ends the wait, and the install goes on. To stop the install, run `spork engines cancel ENGINE`.
- An install ends when Spork stops.
- `update` never makes an older release the default. When Spork cannot compare the newest release with the default copy, it refuses with `[engine_not_comparable]`.
- `rm` deletes the folder of a copy that Spork installed. It deletes no file of a copy that you added.
- `rm` always asks. Without a terminal, it needs `--yes`.
- `rm` refuses a copy that a running model uses, with `[engine_copy_in_use]`. It refuses a copy that an install still writes into, with `[engine_install_running]`. It also refuses the default copy that Spork installed, while that copy can run.
- `check` ends with 7 when the copy cannot run.
- With `--json`, `install` and `update` print one document with `outcome`, `version`, and `install`.
- A command that ends before an install starts, such as at a refusal or at an answer of no, prints no document. The exceptions are `up_to_date` and `default_changed`, where `install` is `null`.
- `outcome` is `installed`, `started`, `failed`, `cancelled`, `interrupted`, `daemon_stopped`, `unknown`, `up_to_date`, or `default_changed`.
- `started` means that `--no-wait` returned before the install ended. `unknown` means that a read of the install failed, and the install may still run.

### See the usage from the terminal

```
spork usage
spork usage --since 7d
spork usage --by key --since 7d
spork usage requests -n 5
```

`spork usage` prints one row for each model, and the total:

```
MODEL         REQUESTS  ERRORS  PROMPT TOKENS  OUTPUT TOKENS  REPLY SPEED
sourdough-7b  42        1       128,400        9,310          61 tok/s
tern-9b       3         0       1,200          240            -
TOTAL         45        1       129,600        9,550          61 tok/s
Since 2031-03-03 13:00, in whole hours.
```

`spork usage --by key` prints one row for each API key:

```
KEY                       REQUESTS  ERRORS  PROMPT TOKENS  OUTPUT TOKENS  REPLY SPEED
ci-runner (a1b2c3d4e5f6)  2         1       1,000          300            50 tok/s
-                         1         0       200            40             39 tok/s
0d0d0d0d0d0d (revoked)    1         0       50             10             18 tok/s
TOTAL                     4         1       1,250          350            46 tok/s
Since 2031-03-03 13:00, in whole hours.
```

`spork usage requests` prints one line for each request:

```
TIME                 KEY                       MODEL         PROMPT TOKENS  OUTPUT TOKENS  DURATION  RESULT
2031-03-04 13:20:11  ci-runner (a1b2c3d4e5f6)  sourdough-7b  1,204          310            6.2 s     200
2031-03-04 13:18:40  -                         sourdough-7b  -              -              0.4 s     503 model_load_failed
```

- The numbers are the ones of the **Usage** page for the same span. **Today** on that page starts at midnight, and `--since` counts back from now.
- `--since` takes a time such as `30m`, `24h`, or `7d`. Spork keeps totals for each hour, so the span starts at a whole hour.
- When the span starts before the days that `history.retention_days` keeps, the span starts at the first kept day, at midnight UTC.
- `MODEL` is the served name of the model.
- `ERRORS` counts the requests with a status of 400 or higher.
- `REPLY SPEED` is the output tokens after the first token of each streamed reply, divided by the time that they took. `-` means that no reply has a speed.
- `KEY` is the name of the API key and its ID. No command prints the value of a key, a prompt, or a reply.
- `-` in `KEY` means the requests without a key, such as a chat in the workbench.
- `(revoked)` after an ID means that the key no longer exists. The history keeps the ID of a key, and not its name.
- `not recorded` in `KEY` means the requests that an earlier version of Spork saved. That version did not record the key.
- Two keys with the same name have two rows.
- `[usage_no_keys]` means that an earlier version of Spork still runs after an update. Run `spork restart`.
- When the setting `history.enabled` is off, `spork usage` ends with 1 and `[usage_history_off]`. `spork usage requests` still works.
- With `--json`, `spork usage` prints `by`, `from`, `to`, `total`, `uncounted_requests`, and the list `models` or `keys`. `uncounted_requests` counts the replies without token counts, whose tokens are in no total.
- In a row of `keys`, `key_id` is empty for the requests without a key, and `null` when the key is not recorded. `key_name` is empty for a revoked key.
- With `--json`, times are in RFC 3339 in UTC, and a value that is not known is `null`.
- A span without a request prints one line and ends with 0.

### Run a benchmark from the terminal

```
spork bench sourdough-7b
spork bench list
spork report --run b-20261224-101500-0a1b2c3d
```

`spork bench` prints the median of each case. The numbers of this example are invented:

```
Sourdough 7B with Basalt 0.11.0, context 32,768 tokens

CASE          FIRST TOKEN  DECODE SPEED  PROMPT SPEED
conversation  0.12 s       41.3 tok/s    520 tok/s
structured    0.13 s       58.0 tok/s    540 tok/s
prose         0.12 s       39.8 tok/s    510 tok/s
prompt-500    0.31 s       40.2 tok/s    2,150 tok/s
prompt-2000   1.10 s       39.9 tok/s    2,380 tok/s

Each value is the median of 3 requests. The warm-up does not count.
Benchmark: b-20261224-101500-0a1b2c3d
Make a device report with it: spork report --run b-20261224-101500-0a1b2c3d
```

The benchmark is the one of the **Bench** page. It has no flag for the cases or their lengths:

| Case | Prompt | Longest reply |
|---|---|---|
| `conversation`, `structured`, `prose` | A short question | 256 tokens |
| `prompt-500` | 500 words | 16 tokens |
| `prompt-2000` | 2,000 words | 16 tokens |

- Spork sends one warm-up, and then each case 3 times, at temperature 0.
- Spork leaves out a prompt case that does not fit the context length of the model.
- `MODEL` takes the same names as `spork load`, and `MODEL:NAME` measures the model with a recipe.
- A loaded model is measured as it is loaded, when you name no recipe.
- While another model is loaded, the command refuses with `[busy]`. Pass `--replace` to unload that model first.
- While another benchmark runs, the command refuses with `[bench_busy]`, and loads and unloads nothing.
- Ctrl+C cancels the benchmark. A second Ctrl+C ends the wait for the cancel.
- Ctrl+C during the load has the effect that it has in `spork load`, and no benchmark starts.
- When you close the terminal, the benchmark goes on. Cancel it on the **Bench** page.
- The command prints no prompt, no reply, and no value of a launch setting.
- When a benchmark fails, the command prints a code. The **Bench** page shows the reason.
- With `--json`, a time is in RFC 3339 form, and a number that was not measured is `null`. A benchmark that did not finish also prints its document.
- `spork bench list` prints the newest benchmark first. `DECODE SPEED` is the median over the cases with a short question.
- For a model whose short name is `list`, pass the model ID.

### Read notifications from the terminal

```
spork notifications
spork notifications read n-1a2b3c4d
spork notifications dismiss n-1a2b3c4d
```

The list has one line for each unread notification:

```
ID          TIME                 KIND             TITLE
n-1a2b3c4d  2026-12-24 11:42:10  load_failed      Sourdough 7B did not load
n-5e6f7a8b  2026-12-24 09:15:02  download_failed  Download failed: example/Plover-3B
```

- The titles are the ones of the workbench. The workbench also shows the text under each title.
- `--all` adds the read notifications and a `READ` column.
- The list marks nothing as read. In the workbench, opening the list marks every notification as read.
- `read` and `dismiss` also change the list of the workbench.
- `dismiss` asks nothing. Spork remembers a dismissed notification for 30 days, so the same event does not raise it again.
- An ID that Spork does not have ends the command with 5 and `[notification_not_found]`.
- With `--json`, each entry has `id`, `created_at`, `kind`, `severity`, `title`, and `read`. `unread` is the number of all unread notifications.
- A kind that this version of the command does not know has the title `Spork has a notice`.

### Shell completion

Turn on completion for the current PowerShell session with this line.

```
spork completion powershell | Out-String | Invoke-Expression
```

Turn on completion for the current bash session with this line.

```
source <(spork completion bash)
```

To keep completion, add the same line to your profile: the file that `$PROFILE` names in PowerShell, or `~/.bashrc` in bash. For `zsh` and `fish`, use the same form with the shell name. Spork does not edit your profile.

- `load`, `run`, and `bench` complete the model IDs of the library. `unload` and `logs` complete the model IDs of the instances.
- Completion also offers the served names and the short names. For `unload` and `logs`, it offers no short name. It offers no name that two models share.
- Each entry shows the name of its model when the name holds only letters, digits, spaces, and `.`, `_`, `-`, or `+`, in up to 80 characters.
- Completion needs a running Spork. When Spork is not running, completion shows nothing, and it starts nothing.
- Completion leaves out an ID or a name that holds a character other than a letter, a digit, `.`, `_`, or `-`.
- `pull` completes the IDs of the catalog that have a download source.
- The downloads commands complete the IDs of the downloads that the action fits.
- `notifications read` completes the IDs of the unread notifications, and `notifications dismiss` the IDs of all of them.
- `engines default`, `engines check`, and `engines rm` complete the engine IDs, then the versions of the copies. `engines install` completes the engine IDs, then the versions that Spork can install. `engines update` and `engines cancel` complete the engine IDs only.
- `load --recipe` and `bench --recipe` complete the recipes of the model that you named.
- `recipes show`, `recipes set`, and `recipes rm` complete the model, then the recipe.
- `run` does not complete a recipe name after MODEL, because cobra gives no flag completion there. `MODEL:` is not completed, because bash splits words at a colon.
- `usage --by` completes `model` and `key`.

## Flags

| Flag | Commands | What it does |
|---|---|---|
| `--all` | `unload`, `ps`, `fit`, `downloads`, `notifications`, `notifications read` | `unload`: unload every loaded model. `ps`: also list the instances that ended. `fit`: check every installed model. `downloads`: also list the finished and the cancelled downloads. `notifications`: also list the read notifications. `notifications read`: mark every notification as read. |
| `--by model\|key` | `usage` | Add up the requests by model, the default, or by API key. |
| `--check ID` | `doctor` | Run only the check with this ID. |
| `--choice CHOICE` | `pull` | The choice of a repository with more than one: its ID, its label, or its quantization. |
| `--control-port PORT` | `serve` | The port of the workbench and the control API, in place of `control.port`. `0` lets the system choose. With `--demo`, the system chooses unless you name a port. |
| `-n, --count COUNT` | `usage requests` | The most requests to print. The default is 20. |
| `--details` | `fit` | Also print the parts of each limit and the source of each number. |
| `--demo` | `serve` | Run with a pretend engine and pretend models, in a temporary home folder that Spork removes when it stops. A later demo removes the folder of a demo that ended without this cleanup. |
| `--engines` | `stop` | Unload every model after the replies in flight end. With `--now`, unload at once. |
| `--fix ID` | `doctor` | Preview the fix with this ID, and apply it after a yes. The fix `home-private` makes an open home folder private. |
| `-f, --follow` | `logs` | Keep printing the new lines until the instance ends. Takes no `--json`. |
| `--force` | `cert export` | Replace the file if it exists. |
| `--from-current` | `recipes set` | Start from the settings that a load without a recipe uses now. Each `KEY=VALUE` changes one of them. |
| `--gateway-port PORT` | `serve` | The port of the gateway, in place of `gateway.port`. `0` lets the system choose. With `--demo`, the system chooses unless you name a port. |
| `--json` | `bench`, `bench list`, `cert show`, `config show`, `doctor`, `downloads`, `engines check`, `engines install`, `engines list`, `engines update`, `fit`, `load`, `logs`, `models list`, `notifications`, `ps`, `pull`, `recipes list`, `recipes set`, `recipes show`, `report`, `status`, `top`, `unload`, `usage`, `usage requests`, `version` | Print JSON for a script. The keys of `status --json` are the same in every state. A control character or a bidirectional mark in a value is written as an escape, such as `\u009b`. |
| `-n, --lines LINES` | `logs` | The number of lines to print, from 1 to 2000. The default is 200. |
| `--model MODEL` | `launch` | Any name that `spork load` takes. For every tool except Claude Code, it must be the model of the tool's settings file. |
| `--no-wait` | `load`, `pull`, `unload`, `engines install`, `engines update` | Return at once, without waiting for the model to load, stop, download, or install. |
| `--now` | `stop`, `restart` | Stop at once and cut the replies in flight. |
| `--once` | `top` | Print one frame and end. |
| `--pin` | `load` | Pin the model, so that Spork does not unload it by itself. |
| `--recipe NAME` | `bench`, `fit`, `load`, `run` | `bench`: measure the model with this recipe. `fit`: check the fit with this recipe of the model. `load`, `run`: load the model with this recipe. |
| `--remove-files` | `downloads cancel` | Also remove the files that arrived. The flag is the consent: the command asks nothing. |
| `--run ID` | `report` | Put the saved benchmark with this ID in the report. Repeat it for more, up to 10. Without it, the report holds the newest finished benchmark. `spork bench list` prints the IDs. |
| `--scope SCOPE` | `keys create` | `inference`, the default, or `inference+models` to also list the models and load one on demand. |
| `--since DURATION` | `usage` | The length of the span up to now, such as `30m`, `24h`, or `7d`. The default is `24h`. |
| `--stdin` | `password set` | Read the password from one line of standard input, for a script. Without a terminal and without `--stdin`, the command ends with `[terminal_needed]`. |
| `--undo ID` | `doctor` | Undo the fix with this ID: put back the value from before the fix. |
| `--wait DURATION` | `stop`, `restart` | How long the replies in flight may run before Spork cuts them, such as `30s` or `5m`. The default is `2m`, the most is `1h`, and `0s` cuts them at once. |
| `--watch` | `ps` | Keep the list on the screen and update it until Ctrl+C. Takes no `--json`. |
| `--yes` | `models rm`, `pull`, `recipes rm`, `engines rm`, `engines install`, `engines update` | Act without a question, for a script. `models rm`, `engines rm`, and `recipes rm` delete without a question. `pull`, `engines install`, and `engines update` answer yes. Each command still prints its preview, its size, or its notice. Without a terminal and without `--yes`, a command that must ask ends with `[confirm_needed]`: `models rm`, `engines rm`, `recipes rm`, `pull MODEL`, `engines install`, and `engines update`. |

`--check`, `--fix`, and `--undo` exclude each other. `--wait` and `--now` exclude each other.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Done. |
| 1 | An error. The message ends with its code in brackets, such as `[port_in_use]`. A `load --pin` that fails ends with 1, and the load goes on. |
| 2 | The command was called wrongly, such as with an unknown flag, or with an empty prompt to `run`. |
| 3 | Spork is not running. From `status`, `stop`, `open`, `restart`, `report`, `bench`, `bench list`, `load`, `unload`, `ps`, `logs`, `run`, `fit`, `models list`, `models rm`, `notifications`, `notifications read`, `notifications dismiss`, `recipes list`, `recipes show`, `recipes set`, `recipes rm`, `downloads`, `pull`, `engines list`, `engines default`, `engines check`, `engines rm`, `engines install`, `engines update`, `engines cancel`, `usage`, `usage requests`, and `top`. |
| 4 | Spork did not answer in time. Spork may still finish an action that it received. Check the state before you run the command again. From `status`, `stop`, `open`, `restart`, `report`, `bench`, `bench list`, `load`, `unload`, `ps`, `logs`, `run`, `fit`, `models list`, `models rm`, `notifications`, `notifications read`, `notifications dismiss`, `recipes list`, `recipes show`, `recipes set`, `recipes rm`, `downloads`, `pull`, `engines list`, `engines default`, `engines check`, `engines rm`, `engines install`, `engines update`, `engines cancel`, `usage`, `usage requests`, and `top`. |
| 5 | No model, download, notification, engine, or engine copy fits the name, or more than one does. No release fits the `VERSION` of `engines install`, and `engines cancel` with no install that runs also ends with 5. From `load`, `unload`, `logs`, `run`, `fit`, `bench`, `recipes list`, `recipes show`, `recipes set`, `recipes rm`, `downloads`, `notifications read`, `notifications dismiss`, `pull`, `engines default`, `engines check`, `engines rm`, `engines install`, `engines update`, and `engines cancel`. |
| 6 | Spork refused the request, such as when another model is loaded, or a benchmark runs already (`[bench_busy]`), or a download or an engine change is refused, or the model does not have the recipe (`[recipe_not_found]`). From `load`, `unload`, `logs`, `run`, `fit`, `bench`, `recipes list`, `recipes show`, `recipes set`, `recipes rm`, `downloads`, `notifications`, `notifications read`, `notifications dismiss`, `pull`, `engines default`, `engines rm`, `engines install`, `engines update`, and `engines cancel`. `engines cancel` ends with 6 and `[engine_install_ended]` when the install has ended already. `fit` also ends with 6 for a model that the engine does not support. |
| 7 | The load failed, the model was unloaded before the wait ended, the wait ran out of time, or a reply failed. A benchmark that fails, or that another client canceled, also ends with 7. A download that failed, was paused, or was canceled before the wait of `pull` ended also ends with 7. So does a download that Spork no longer lists (`[download_missing]`), and a finished download whose model the model list does not show (`[model_not_listed]`). From `load`, `unload`, `run`, `bench`, `pull`, `engines install`, `engines update`, and `engines check`. An engine install that fails or is cancelled ends with 7, and so does a copy that cannot run in `engines check`. |
| 8 | The model will not fit. From `fit` with a `MODEL`. A model that the engine does not support ends with 6. |
| 130 | `spork serve` ended at once at a second Ctrl+C. |
| 130 | Ctrl+C during `bench`. Spork cancels the benchmark, and the model stays loaded. |
| 3 or 4 | Ctrl+C during `bench`, when the cancel does not reach Spork: 3 when Spork is stopped, and 4 when it gives no answer. After a 4, the benchmark may go on. See `spork bench list`. |
| 130 | Ctrl+C during the wait of `load`, `unload`, or `run`. The load or unload goes on. The one exception is a `load --replace` that this command sent, while its load still waits for the replies: the queued load is canceled, and the loaded model stays. The command also ends with 130 when Spork had begun to unload the loaded model, and when the new model has started to load or is ready, because Spork then does not cancel the load. |
| 7 | Ctrl+C during the wait of a `load --replace` that this command sent, when another request had stopped that load after Spork had begun to unload the loaded model. `spork ps` shows what is loaded. |
| 7 or 130 | Ctrl+C during the wait of `load`, when the new model had loaded and Spork had begun to unload it: 7 when Spork had unloaded another model for this load, and 130 otherwise. The command says that the model loaded. `run` has no `--replace`, so its wait exits with 130 in this case. |
| 7 | Ctrl+C during the wait of `load` or `run`, when another request stopped the load before it was ready. The command says how the load ended, such as `X did not load. [load_stopped]`. |
| 3 or 4 | Ctrl+C during the wait of a `load --replace` that this command sent, when the cancel does not reach Spork: 3 when Spork is stopped, and 4 when it gives no answer. The command makes no claim about the models. Check them with `spork ps`. |
| 130 | Ctrl+C during a one-reply `run`. The reply stops. |
| 130 | Ctrl+C during `logs -f`. The model keeps running. |
| 130 | Ctrl+C during `ps --watch`. The models keep running. |
| 130 | Ctrl+C during `top`. The view only reads, so nothing else changes. |
| 130 | Ctrl+C during the wait of `pull`. The download goes on. |
| 130 | Ctrl+C during the wait of `engines install` or `engines update`. The install goes on. Cancel it with `spork engines cancel`. |

`spork launch` ends with the exit code of the agent. It ends with 1 when the model does not load. For a load that it started and that does not end ready, it prints the same text as `spork load`.

`spork doctor` ends with 0 also when a finding
fails: read the grade.

`spork report` ends with 1 when Spork refuses the report. The message ends with one of these codes:

- `[bench_not_found]`: a `--run` ID names no saved benchmark.
- `[bench_not_done]`: a `--run` ID names a benchmark that did not finish.
- `[bench_report_too_many]`: the command names more than 10 benchmarks.

## Environment

| Variable | What it does |
|---|---|
| `SPORK_HOME` | The home folder of Spork, as a full path. The default is `%LOCALAPPDATA%\Spork`. |

## Settings

Spork keeps its settings in `config.toml` in its home folder. The file holds only the settings that
differ from the defaults. Change a setting with `spork config set`, on the **Settings** page, or in the
file.

When a command cannot read the run file, the admin token file, or the config file, the error names the kind of file, and not its path. The errors of `spork serve` can hold the path.

For the config file, that error also names `spork config path`, which prints where the file is. The `spork config` commands still print the path of a config file that they cannot read.

Restart Spork after a change with `spork config set` or in the file, so that every setting takes
effect. A change on a page of the workbench takes effect as the page says.

| Setting | Default | What it does |
|---|---|---|
| `control.host` | `127.0.0.1` | The address of the workbench and the control API: `127.0.0.1` for this machine only, or `0.0.0.0` for every IPv4 address of the machine. `0.0.0.0` serves other devices over HTTPS. It needs `control.lan` and a workbench password. |
| `control.port` | `8765` | The port of the workbench and the control API. |
| `control.lan` | `false` | Allows a `control.host` that other machines reach. |
| `gateway.host` | `127.0.0.1` | The IP address of the gateway: `127.0.0.1`, `::1`, another address of this machine that is not loopback, or `0.0.0.0`. An address that other machines reach needs `gateway.lan` and an API key. An address with a zone, such as `fe80::1%eth0`, is refused. |
| `gateway.port` | `7775` | The port of the gateway. |
| `gateway.lan` | `false` | Allows a `gateway.host` that other machines reach. |
| `gateway.load_on_demand` | `true` | Lets a request for a model that is not loaded load it. |
| `gateway.on_demand_engines` | `basalt` | The engines whose models load on demand: `basalt`, `llamacpp`, and `vllm`, each once. An empty list turns load on demand off. |
| `network.addresses` | empty | Further addresses at which other devices reach this machine, such as the address of Windows in front of WSL2. At most 8 private IPv4 addresses. A listener on this machine only ignores them. To empty the list, run `spork config set network.addresses ""`. |
| `models.dir` | empty | The main models folder: Spork downloads into it and can delete models in it. |
| `models.extra_dirs` | empty | Other folders that Spork reads models from. |
| `engines.port_min` | `7781` | The first port of the range for engine processes. |
| `engines.port_max` | `7799` | The last port of the range for engine processes. |
| `engines.dirs` | empty | Folders that hold a copy of an engine: its install folder or its `bin` folder. |
| `engines.cublas_dir` | empty | On Linux, a folder that holds `libcublas.so.13` and `libcublasLt.so.13` for Basalt. Spork checks every file, link and subfolder in the folder: no other account can change them, and the folder holds no `glibc-hwcaps` or `tls` subfolder. A link must lead to a file in the folder. Empty means the libraries of the install or of the system. Restart Spork after a change. It has no effect on Windows. |
| `engines.repos.<engine>.repo` | empty | The repository that the engine follows: `owner/name` on GitHub, or an `https://` address. Empty means the default repository. `<engine>` is `basalt`, `llamacpp`, or `vllm`. |
| `engines.repos.<engine>.accepted` | empty | The repository from which you accepted installs that Spork cannot verify. It counts only while it equals the repository that the engine follows. |
| `updates.check` | `true` | Look for new releases of the engines and of Spork 2 minutes after the start and then once a day. |
| `power.sleep_guard` | `true` | Reserved for the sleep guard, which is not built yet. Spork does not read it. |
| `power.throttle_guard` | `true` | Reserved for the throttle guard, which is not built yet. Spork does not read it. |
| `power.lid_policy` | `warn` | Reserved for the lid policy, which is not built yet: `warn`, `unload`, or `ignore`. Spork does not read it. |
| `ui.theme` | `system` | `system`, `linen`, or `cast-iron`. Spork does not read it yet: the workbench keeps the theme in the browser, and the switch is at the foot of the navigation. |
| `ui.plain_speech` | `false` | Shows the literal text in place of every flavoured one. Spork does not read it yet: the workbench keeps this switch in the browser. |
| `logs.max_size_mb` | `10` | The size in MB at which a log file is rotated. |
| `logs.max_files` | `5` | The number of rotated files that Spork keeps for each log. |
| `history.enabled` | `true` | Keeps the usage history. |
| `history.retention_days` | `400` | The number of days that Spork keeps the usage history, from 1 to 36500. |
| `chat.keep_history` | `true` | Keeps the conversations that clients save through `/api/v1/chats`, in `history\chats\`. Off stops new saves and deletes nothing. |

The control port and the gateway port must differ, must not be 80, and must be outside the engine
range.
