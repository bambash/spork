# Security model

This page explains what Spork exposes on your machine and network, what secrets it keeps and how,
and what it sends out of the machine.

[SECURITY.md](../SECURITY.md) is the policy: how to report a vulnerability and what is in scope.
[Design section 7](design.md#7-security-and-privacy) has the full threat model.

## What listens where

| Listener | Default address | Who can reach it | Settings |
|---|---|---|---|
| The workbench and the control API | `127.0.0.1:8765` | Programs on this machine. | `control.host`, `control.port`, `control.lan` |
| The gateway | `127.0.0.1:7775` and `[::1]:7775` | Programs on this machine. | `gateway.host`, `gateway.port`, `gateway.lan` |
| Each engine process | `127.0.0.1`, a port from 7781 to 7799 | Programs on this machine that have the key of the engine. Spork holds that key. | `engines.port_min`, `engines.port_max` |

By default nothing listens on the network. Each listener holds its address and port for itself, so
no other program can share them while Spork runs.

Loopback is not private: every web page in your browser can send a request to `127.0.0.1`. So both
listeners check the `Host` header and the `Origin` header of each request, take JSON bodies only,
and send no CORS headers.

The control API also needs a token, which a browser never sends on its
own. The gateway refuses every request from a web page.

### On the network

Both listeners can listen on the network, and each needs two steps:

- The workbench listens on every IPv4 address only with `control.host` set to `0.0.0.0`,
  `control.lan` set to `true`, and a workbench password. Without a password, it stays on
  `127.0.0.1`.
- The gateway listens on a network address only with `gateway.lan` set to `true` and at least one
  API key. Then every request needs a key, except the health check.

**The connection is plain HTTP.** Anybody who can watch the network can read the password, the
session, the keys, the prompts, and the replies.

Use the network mode only on a network that you trust. Spork changes no firewall rule: Windows decides whether another device reaches the port.

## Sign-in and the admin token

The control API takes one kind of credential: a bearer token in the `Authorization` header. Spork
reads no token from an address or a cookie.

- **The admin token.** Spork writes it to `run\admin.token` in its home folder at its first start.
  The `spork` command reads it there. Only your account can read the `run` folder.
- **Workbench sessions.** `spork open` asks for a one-time code with the admin token, and opens the
  browser with the code in the address fragment. Then:
  - The fragment reaches no server log.
  - The code works once, for 60 seconds.
  - The workbench trades it for a session token and keeps that in the browser storage of its own
    address.
  - Sessions end after 30 days without use, and at the latest after 90 days.
- **The workbench password.** It lets a device on the network sign in.
  - Spork allows at most 5 wrong passwords a minute, for all callers together.
  - A session made on the network manages Spork, not the machine.
    - It can manage models, downloads, launch settings, benchmarks, usage, the update check, the model folders, and stop.
    - It needs the machine to change what Spork runs or who can connect: engine folders, engine installs and removals, engine repositories, gateway keys, the gateway address, the workbench address, and the password.
    - It needs the machine to change other programs: the setup of a coding agent, and Doctor fixes.
    - A device that signs in sees the folder paths that the workbench shows.

Before the `spork` command sends the admin token on a connection, it asks the server to prove that
it knows the token. A program that took the port of a stopped Spork cannot pass that proof, so it
never sees the token.

The workbench makes a weaker form of the same check. On a machine that other
people use, open the workbench with `spork open`, which makes the full check.

## Secrets and how Spork keeps them

| Secret | Where | In what form |
|---|---|---|
| Admin token | `run\admin.token` | The token. Only your account can read it. |
| Workbench sessions | `run\sessions.json` | Digests of the session tokens. |
| Workbench password | `run\password.json` | A PBKDF2-HMAC-SHA-256 hash with a random 16-byte salt and 600,000 iterations. |
| Gateway API keys | `state\keys.json` | A salted SHA-256 hash of each key. Spork shows a key once, when it creates it. |
| Engine keys | `run\instances\<id>\` | A file that only your account can read. An engine gets its key from a file or the environment, never from its command line. |
| Hugging Face token | Not kept by Spork. | Spork reads it at each request from `HF_TOKEN`, `HUGGING_FACE_HUB_TOKEN`, or the token file of the Hugging Face tools. |
| The key of the Claude Code setup | `%USERPROFILE%\.claude\settings.json` | The key in plain text, in the settings file of Claude Code. Undo revokes it. |

A secret never shows in a command line, a log, an error, an API answer, or the workbench after its
creation.

## What Spork sends out of the machine

Spork goes online by itself for two things only: the daily check for new engine releases, and the
daily check for a new release of Spork. Every other request follows something that you asked for.

| Traffic | To | When | How to turn it off |
|---|---|---|---|
| The release list of each engine that Spork can install | `api.github.com`, or the host of the repository that you set for the engine | About 2 minutes after Spork starts, then once a day. Also when you select **Check for updates** on the **Engines** page. A list younger than a day comes from the cache. | `spork config set updates.check false`, or the **Updates** part of the **Settings** page. The button on the **Engines** page still works. |
| The release list of Spork | `api.github.com`, for the repository `bambash/spork` | About 2 minutes after Spork starts, then once a day. Only a release build asks, and a build from source does not. A list younger than a day comes from the cache. | `spork config set updates.check false`, or the **Updates** part of the **Settings** page. |
| Hugging Face search, repos, and model cards | `huggingface.co` | When you search or open a repo on the **Discover** page. | Do not search. |
| Hugging Face downloads | `huggingface.co`, and the file-storage hosts that it redirects a download to | When you download. A download that was running or waiting when Spork stopped goes on when Spork starts again. | Pause or cancel the download in the **Downloads** list. |
| The archive of an engine release | The release pages of the repository of the engine on `github.com`, or the host of the repository that you set | When you install or update an engine. | Do not install. |
| The pinned `uv` program | `github.com/astral-sh` | During the first install of Basalt, and when the kept copy fails its check. | Do not install. |
| The cuBLAS libraries of Basalt | `developer.download.nvidia.com` | During an install of Basalt, only when no copy on the laptop has the libraries. | Do not install. |
| Python and the Python packages of an engine | The addresses that the lock file of the release names | During an install of Basalt, when `uv` makes the Python environment. | Do not install. |

Each request that Spork itself sends has the `User-Agent` header `spork/<version>`, and nothing
about the machine or about you. The requests for Python and its packages come from `uv`, with the
header of `uv`. Spork sends your Hugging Face token only to the host of the Hub, never to a
host that a download redirects to.

Spork sends nothing else. It sends no telemetry, no crash report, and no identifier.

It never sends a prompt, a reply, or the content of your files to anybody. Spork does not look for new releases of
itself, and it does not fetch a newer catalog.

## What Spork logs

- **The daemon log**, `logs\daemon.log`: one line for each gateway request with the method, the
  path, the instance, the status, the time, the size of the answer, and the ID of the key. It holds no header, no query, no body, no prompt, and no reply. The log is rotated at `logs.max_size_mb`.
- **The engine logs**: what each engine prints. Spork masks the engine key in the lines that it
  shows. What an engine prints is up to the engine.
- **The usage history**, in `history\`: for each model and hour, the number of requests, tokens, and timings. It keeps no text. `history.enabled` turns it off, and the **Usage** page clears it.

`spork doctor` and its JSON form show folder paths. Read them before you share them.

## How Spork checks downloads

- **Engines.** Spork checks each release in these steps:
  - Spork reads the manifest of the release before it downloads the archive.
  - A Basalt release from its default repository must carry a valid signature of the key that is
    built into Spork.
  - Spork then checks the size and the SHA-256 of the archive before it unpacks anything.
  - It unpacks under limits of size and number of files, and checks the layout before anything runs.
- **Unverified repositories.** A release that Spork cannot verify has only a checksum from the same
  release. Then:
  - That proves that the download is complete.
  - It does not prove who published it.
  - Spork installs such a release only from a repository that you accepted.
  - Installing a release runs its code on your machine.
- **`uv`.** Spork pins the version and the SHA-256 of `uv`, and checks the program again before each
  use.
- **Models.** Spork checks the size of each file, and its SHA-256 when the Hub states one, before
  the model shows in the library.

## The settings files of other programs

Spork changes the settings file of a coding agent only when you apply a change that you previewed.
It keeps a copy of the old file and records the SHA-256 of what it wrote, so Undo can tell whether
you changed the file since. See [Coding agents](guide/tools.md).

## What Spork does not defend against

- Software that already runs as your user. It can read the files that Spork can read.
- Anybody who can watch the network while you use the network mode.
- A proxy or a tunnel on this machine in front of the workbench. Every caller behind it counts as a
  caller on this machine. Do not put one in front of the workbench.

## Report a problem

Do not open a public issue for a vulnerability. [SECURITY.md](../SECURITY.md) says how to report it
in private.
