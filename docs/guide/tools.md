# Coding agents

This page shows you how to connect Claude Code, Codex, OpenCode, Pi, OpenClaw, and Hermes Agent to a model that Spork serves:
with the one-step setup, or with `spork launch`.

## The two ways

| Way | What it does | When to use it |
|---|---|---|
| Setup on the **Integrations** page | Changes the settings file of the agent, so every session of the agent uses Spork. Keeps a copy of the old file, and can undo the change. | You want the agent to use Spork all the time. |
| `spork launch` | Starts the agent once with the settings in its environment. Changes no file for Claude Code. | You want to try Spork, or switch between Spork and another service. |

## Set up an agent in one step

1. Start Spork and load a model on the **Models** page. The setup writes the name of the newest loaded
   model.
2. Open the **Integrations** page. Each agent shows its state: **Found, not set up**, **Set up**,
   **Changed after setup**, **Not found**, or **Set up by hand**.
3. Select **Preview** on the agent. The page shows the settings that Spork writes as a diff, with the new API key masked. A value that Spork replaces shows as `********`, and the rest of the file does not show.
4. Read the change, then select **Apply**.
5. Select **Test**. Spork sends one short request through the gateway in the form that the agent
   uses, and shows the answer.

To change the model later, load the new model and apply the setup again.

## What the setup changes

| Agent | File | What Spork sets |
|---|---|---|
| Claude Code | `%USERPROFILE%\.claude\settings.json` | In the `env` block: `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`, and `CLAUDE_CODE_MAX_CONTEXT_TOKENS` when the context length is known. |
| Codex | `%USERPROFILE%\.codex\config.toml` | `model`, `model_provider`, and `model_context_window`, and the table `model_providers.spork` with `base_url`, `env_key = "SPORK_API_KEY"`, and `wire_api = "responses"`. |
| OpenCode | `%USERPROFILE%\.config\opencode\opencode.json` | `model`, and the provider `spork` under `providers`, with the gateway address and the model. The key comes from the variable `SPORK_API_KEY`. |
| Pi | `%USERPROFILE%\.pi\agent\models.json` | The provider `spork` under `providers`, with `baseUrl`, `api` set to `openai-completions`, `apiKey` set to `$SPORK_API_KEY`, and the model under `models`. Pi keeps its default model in another file, so Spork does not change it. |
| OpenClaw | `%USERPROFILE%\.openclaw\openclaw.json` | `agents.defaults.model.primary`, and the provider `spork` under `models.providers`, with `baseUrl`, `api` set to `openai-completions`, `apiKey` set to `${SPORK_API_KEY}`, and the model under `models`. |
| Hermes Agent | `%LOCALAPPDATA%\hermes\config.yaml` | In the `model` block: `provider` set to `custom`, `base_url`, `default`, `key_env` set to `SPORK_API_KEY`, and `context_length` when the context length is known. |

Spork changes only these keys. Every other setting, the order of the keys and the comments stay as
they were.

API keys:

- For Claude Code, **Apply** creates an API key named `Claude Code` with the scope
  `inference+models`, and writes it into the file. If it is your first key, every program that
  calls the gateway needs a key from then on.
- Codex, OpenCode, Pi, and OpenClaw read the key from the variable `SPORK_API_KEY`. The file holds
  no key. Set that variable yourself, or start the agent with `spork launch`, which sets it.
- Hermes Agent: Spork writes `key_env` set to `SPORK_API_KEY`, and `spork launch hermes` sets that
  variable. The file holds no key.
- The OpenClaw Gateway service reads the same file. Give the service the variable `SPORK_API_KEY`
  when the gateway has an API key.

Spork does not change the file in these cases. The page then shows the settings for you to copy by
hand:

- Claude Code: `CLAUDE_CONFIG_DIR` is set.
- Codex: `CODEX_HOME` is set.
- OpenCode: an `opencode.jsonc` file exists.
- Pi: `PI_CODING_AGENT_DIR` is set.
- OpenClaw: `OPENCLAW_CONFIG_PATH`, `OPENCLAW_STATE_DIR`, or `OPENCLAW_HOME` is set, or `HOME`
  names another folder.
- Hermes Agent: `HERMES_HOME` or `HERMES_DATA_DIR_SUFFIX` is set, or `LOCALAPPDATA` names a folder
  other than `%USERPROFILE%\AppData\Local`.
- Claude Code: the drive of the settings file keeps no access rights, such as a FAT32 or exFAT drive.
  Use `spork launch claude-code`, which writes no key to a file.

For Claude Code, **Apply** also stops when Spork cannot make a file in the settings folder that only your account can open. Spork then creates no API key and does not change the settings file. Use `spork launch claude-code`.

Spork cannot read some forms of a settings file. For these forms, Spork changes nothing and shows the entry to copy by hand:

- Codex: `config.toml` has a string over more than one line, has a setting that Spork writes twice,
  or defines `model_providers.spork` in another form than a `[model_providers.spork]` table.
- Claude Code, OpenCode, Pi, and OpenClaw: the file starts with a byte-order mark.
- OpenClaw: `openclaw.json` has an unquoted key or a single-quoted string. Trailing commas are fine.
- Pi: `models.json` has a comment.
- Hermes Agent: `config.yaml` has tabs for indentation, flow style in the `model` block, anchors and
  aliases, more than one document, multi-line values, or unusual characters. Spork then shows the
  entry to copy by hand.

## The backup and the undo

Before it changes a file, Spork writes a copy of it beside the file, named
`<file>.spork-backup-<time>`, such as `settings.json.spork-backup-20261220T101500Z`. If the file did
not exist, Spork creates it.

To undo the change, select **Undo** on the **Integrations** page. Undo puts the copy back, or removes the file that Spork created. For Claude Code it also revokes the key.

Spork undoes the change only while the file still holds what Spork wrote. If you changed the file after the setup, the state is **Changed after setup**, and Spork leaves the file to you.

## Start an agent with `spork launch`

`spork launch` starts an agent with the model that Spork serves:

```
spork launch claude-code --model example-model-7b
```

`--model` takes any name that `spork load` takes.

The tools are `claude-code`, `codex`, `opencode`, `pi`, `openclaw`, and `hermes`. The agent must be installed and on your `Path`.

The command:

1. Loads the model when no loaded model serves it, and waits for the load. Without `--model`, it
   uses the model that is loaded.
2. Creates an API key for this start when any key exists, or when the gateway listens on a network
   address. It passes the key in the environment of the agent only.
3. Starts the agent in your terminal. Arguments after `--` go to the agent.
4. Revokes the key when the agent ends. The exit code of the agent is the exit code of the command.

| Agent | What the command runs | Needs the setup first |
|---|---|---|
| Claude Code | `claude` | No |
| Codex | `codex` | Yes |
| OpenCode | `opencode` | Yes |
| Pi | `pi --provider spork --model MODEL` | Yes |
| OpenClaw | `openclaw chat`, the local terminal mode, which starts no Gateway | Yes |
| Hermes Agent | `hermes` | Yes |

An agent that needs the setup reads the gateway address and the model from its settings file. Set it
up on the **Integrations** page first. For these agents, `--model` must be the model of the settings
file.
