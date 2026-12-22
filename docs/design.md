# Spork design

Spork is the local inference workshoppe for RTX Spark laptops. This document defines the
product, architecture and decisions. See [roadmap.md](roadmap.md) for the plan,
[field-notes.md](field-notes.md) for the machine knowledge, and [brand.md](brand.md) for
the look and voice.

When code and this document disagree, fix one in the same pull request. The code is wrong
or this document is stale.

## 1. Product

### 1.1 Who it is for

Spork targets RTX Spark owners. The laptop runs Windows 11 on Arm with an NVIDIA N1X SoC.
Firmware gives part of the shared memory pool to the GPU. The owner runs large language
models locally and connects coding agents and chat clients to them.

Spork is the first tool an owner installs. It must be useful before any engine or model
is on the disk.

### 1.2 What it does

| Pillar | What the user gets |
|---|---|
| **Doctor** | A health inspection of the machine: memory share, page file, driver, runtimes, disk, caches. Each finding has a plain explanation and, where safe, a fix the user can apply and undo. |
| **Guardrails** | While a model is loaded, Spork keeps the machine out of the sleep states that crash it, and stops Windows from throttling the engine. |
| **Engines** | Spork installs Basalt, llama.cpp and vLLM, or adopts copies already on the disk. It verifies each download, records the version, watches for new releases, shows what changed, and keeps the previous version for rollback. |
| **Models** | One library across formats (Basalt packs, GGUF, safetensors). A curated catalog of models verified on RTX Spark. Hugging Face search and downloads that resume and verify. Honest labels for fit and speed. |
| **Serve** | Load and unload with admission control for GPU memory and Windows RAM. An OpenAI and Anthropic compatible gateway with API keys, load on demand, idle unload, and pinning. |
| **Workbench** | Chat, benchmarks, live vitals, logs, and usage history in one window. |
| **Desktop** | A tray icon, a native window, start at sign-in, an installer that needs no administrator rights, and signed self-updates. |
| **Integrations** | One-step setup for coding agents and clients, with a backup, a diff, an undo, and a connection test. |
| **Prep** | Conversion of models to Basalt packs with the recipes that are known to work. |

### 1.3 Principles

1. **Lessons learned are features.** Every crash, slowdown and failed load recorded on
   the reference machine becomes a check, a guard or a rule. See field-notes.md.
2. **Friendly first, advanced always.** The default path needs no decisions the user
   cannot make. Every setting, the exact command line, and the raw log stay one step away.
3. **Tell the truth about memory.** The GPU share, Windows RAM, the commit limit and
   page-locked memory are different limits. Spork shows which one a model will hit.
4. **Show what will happen before it happens.** Spork shows the effective settings and the
   command line before a start, and the diff before it changes a file it does not own.
5. **Do not surprise the machine.** Spork changes no system setting without consent. Each
   change is recorded and can be undone.
6. **No telemetry.** Spork sends nothing about the user or the machine. The only network
   traffic is listed in section 7.4 and the user can turn each kind off.
7. **Public from the start.** Nothing in the product assumes one user, one machine, one
   drive letter or one model folder.

### 1.4 Engines

| Engine | Role | Formats | Notes |
|---|---|---|---|
| **[Basalt](https://github.com/jesdga95/basalt)** | Primary | `.basalt` packs | Fastest measured engine for the supported model families. Its server is Python on top of a C++/CUDA engine. |
| **[llama.cpp](https://github.com/ggml-org/llama.cpp)** | General purpose | GGUF | Widest model support. Two build channels: the upstream release and the Unsloth build that adds a GPU expert cache for very large MoE models. |
| **[vLLM (Windows Arm64 port)](https://github.com/devjeonghwan/vllm-for-rtx-spark)** | Advanced | safetensors | Batching and long context for supported checkpoints. A community port with a heavy install. |

The engine contract is in section 4. A fourth engine, the **fake engine**, exists for
tests, demos and screenshots. It needs no GPU.

### 1.5 Not in scope for the first release

- Training and fine-tuning.
- Image, audio and video generation engines.
- Machines other than RTX Spark, except Basalt on Linux x86-64/WSL2. Spork starts on other
  machines, says that the machine is not an RTX Spark, and makes no promises about other engines
  or features.
- A cloud account, a remote relay, or multi-machine clustering.
- Running as a Windows service.

## 2. Architecture

### 2.1 Processes

```
spork-app.exe  (tray icon and window, GUI subsystem)
     |  starts and watches
     v
spork.exe serve  (the daemon, one per user)
     |-- control listener   127.0.0.1:8765   workbench UI + admin API (loopback only)
     |-- gateway listener   127.0.0.1:7775   OpenAI + Anthropic API (LAN only by opt-in)
     |-- engine processes   127.0.0.1:778x   one model per engine process
     |-- job workers        downloads, installs, conversions, benchmarks
spork.exe <command>  (the CLI, talks to the daemon over the admin API)
```

- One Go module builds two executables. `spork.exe` is the CLI and the daemon.
  `spork-app.exe` is the tray icon and the window.
- The daemon runs in the user's session, not as a service. No part of Spork needs
  administrator rights. A Doctor fix that needs them says so and asks first.
- Engine processes are children of the daemon and **outlive it**: a daemon restart or a
  Spork update must not unload a model. A daemon that stops leaves a ready engine
  running and stops an engine that is still loading. The next daemon takes a ready
  engine over (section 6.2). `spork stop --engines` unloads every model first.
- A stop lets the replies in flight end first. `spork stop` and `spork restart` wait up to
  two minutes by default (`--wait <duration>`, at most one hour; `--now` waits for
  nothing). From the stop request on, the gateway takes no new request for a model. When
  the wait ends, the gateway cuts the replies that still run, and a streamed one ends with
  an error event with the code `gateway_stopping`. A second stop request, or Ctrl+C in the
  command that waits, cuts them at once. A stop by a signal or a console close waits for
  nothing and cuts the same way. With no reply in flight a stop takes no longer than
  before. A whole stop takes at most the wait and the 10 seconds of the shutdown.
  The daemon writes the outcome of the wait to `stop.json` in the run folder before it
  removes the run file. The command builds its last line from that file, and the polled
  count is used only for the progress line.
- Every engine listens on loopback only. The gateway is the only door for other
  machines.

### 2.2 Packages

The table is in layer order: entry points first, leaf packages last.

| Package | Responsibility |
|---|---|
| `cmd/spork`, `cmd/spork-app` | Entry points only. |
| `internal/cli` | Commands. Each command calls the admin API or runs locally. |
| `internal/shell` | Tray icon and window. |
| `internal/daemon` | Wires the services, owns the listeners, single instance, shutdown. |
| `internal/api` | Control-plane HTTP handlers, security middleware, the event stream. |
| `internal/api/client` | The Go client for the admin API, and the run file that locates the daemon. Used by the CLI and the tray. |
| `internal/api/password` | The workbench password: its rules, the record of its file, the hash and the check. It imports `store` and nothing else from Spork. |
| `internal/integrations` | Agent and client setup. |
| `internal/bench` | Benchmarks, results, and the device report. |
| `internal/gateway` | The data-plane proxy, keys, load on demand, the request log. |
| `internal/usage` | Usage history. |
| `internal/notify` | The notifications of the workbench: the list, its file, the keys that stop duplicates, the sources that turn the events of other services into notifications, and the daily check of the engine releases and of the releases of Spork. It imports `store`, `events`, `fetch` (to order versions), `version` (the release repository of Spork) and `api/apitypes`, and nothing else from Spork. |
| `internal/chats` | The saved conversations, which clients write through `/api/v1/chats`: one file each, their IDs, revisions, and limits. It imports `store`, `events`, and `api/apitypes`, and nothing else from Spork. |
| `internal/fleet` | Instances, admission, the load queue, eviction, re-attach. |
| `internal/advisor` | Turns a failure into an explanation and next steps. |
| `internal/doctor` | Checks, findings, fixes, the undo journal, the grade. |
| `internal/guard` | Sleep guard, throttle guard, lid and suspend policy. |
| `internal/prep` | Conversion jobs. |
| `internal/recipe` | Launch settings: rules as data, user overrides, rendering. |
| `internal/enginemgr` | Installations, channels, installs, update tracking, rollback. |
| `internal/engine/{basalt,llamacpp,vllm,fake}` | One adapter per engine. |
| `internal/engine`, `internal/engine/enginetest` | The engine contract, shared types, and the contract test for adapters. |
| `internal/hub` | Hugging Face search, repo detail, the download manager. |
| `internal/catalog` | The curated catalog and its refresh. |
| `internal/fit` | The memory fit model. |
| `internal/models` | Format readers, library scan, families and variants. |
| `internal/telemetry` | The sampler and the history ring. |
| `internal/machine` | Hardware identity and the memory share. |
| `internal/selfupdate` | Spork's own update. |
| `internal/install` | Per-user install, uninstall, start at sign-in. |
| `internal/fetch` | Verified downloads, the release-feed client, signature checks. |
| `internal/proc` | Process start, trees, identity, stop, log capture. |
| `internal/tlscert` | The certificate authority of Spork and the certificate of the workbench: making, reading and issuing again, and the fingerprints. It imports config and store and nothing else from Spork. |
| `internal/config` | Home directory, file layout, the config file, defaults, validation. |
| `internal/store` | Atomic files, JSON files and append-only logs. |
| `internal/events` | In-process publish and subscribe. Services publish; the API streams it to the workbench. |
| `internal/httpguard` | The request checks that both listeners share: the `Host` allow-list, the `Origin` and fetch-site checks, JSON-only bodies, and whether a request came over TLS. It holds no state. |
| `internal/api/proof` | The proof that the daemon knows a token: the keys, the message, the session digest, the public session ID and the credential of a session for a run. The API server and its Go client share it. It holds no state. |
| `internal/webui` | The embedded workbench build and its file server. |
| `internal/winsys` | Thin Win32 bindings with stubs for other systems, and the memory and disk reads of Linux. No policy. |
| `internal/api/apitypes` | The wire types. TypeScript types are generated from them. |
| `internal/units` | The text of a size, as the command line and the messages that Go writes show it. The workbench has the same rule in its own code, and one file of cases, which both test suites read, proves that the two agree. |
| `internal/version` | The build identity. |
| `web/` | The workbench source (TypeScript). |

Dependency rules:

1. A package imports only packages **below** it in this table.
2. `events`, `httpguard`, `api/proof`, `webui`, `winsys`, `apitypes`, `units` and
   `version` import nothing from Spork. `store` imports `winsys` and nothing else from
   Spork: a file that holds a secret must be private from the moment it exists, whatever
   the access list of its folder is, and on Windows only a Win32 call can create it so.
3. Adapters do not import each other.
4. A package that needs something from a package above it takes an interface as a
   constructor argument, and the daemon passes the real thing. Example: the sleep guard
   asks "is anything loaded?" through an interface that the fleet satisfies.

### 2.3 Files on disk

Everything lives under one home directory: `%LOCALAPPDATA%\Spork`, or `SPORK_HOME` when
set. Demo mode (`spork serve --demo`) is the exception: it ignores both, runs in a new folder
in the temporary folder of the system, and removes that folder when it stops.

```
config.toml            user settings
config.toml.lock       held while a writer changes config.toml; the file exists only during a change
run\daemon.json        process ID, creation time and, on Linux, boot ID, ports, start time of the running daemon
run\stop.json          outcome of the last stop: process ID, replies in flight, replies cut, time waited (written at each stop, removed by the next start)
run\daemon.lock        held by the running daemon, so a second one does not start
run\admin.token        admin API token (readable by the user only)
run\sessions.json      the workbench sessions, as digests (readable by the user only)
run\password.json      the workbench password as a salted PBKDF2 hash, when one is set (readable by the user only)
run\ca.pem, run\ca.key            the certificate authority of Spork and its key (readable by the user only), made at the first start with the workbench on the network
run\workbench.pem, run\workbench.key   the certificate of the workbench on the network and its key (readable by the user only)
run\instances\<id>\    files of one engine start: its key files (owner only), a rendered config
state\*.json           fleet, the saved launch settings of each model (model-settings.json, readable by the user only), the facts that the owner sets for the model list of the gateway (model-facts.json, readable by the user only), installations, jobs, doctor journal, integrations journal (integrations-journal.json: one entry for each applied change, with the SHA-256 of what Spork wrote; no key value), API keys as salted hashes (keys.json, readable by the user only) and their last use (keys-used.json), notifications (notifications.json, readable by the user only: at most 200 notifications, and the key of each dismissed one for 30 days)
state\setup.json       the choices of the first-run setup: the steps skipped, the invite dismissed, the first reply, finished (setup.json, readable by the user only: at most six step names and the save time; a change is refused while the file cannot be read)
<file>.spork-backup-<UTC time>   a copy beside a settings file of another program, made before Spork changes that file on an applied integration (owner only); Undo puts it back and removes it
recipes\*.toml         launch settings per model
engines\<engine>\<version>\   managed engine installs
engines\.staging\<job>\   the download and the unpack of an install that runs
tools\uv\<version>\    the pinned uv that Spork manages, with the SHA-256 of its program
tools\python\          the Pythons that uv installs for the environments of engines
logs\                  daemon log, one log per engine start, job logs (rotated)
logs\installs\         the output of uv and of the doctor of an engine, per install
cache\                 release feeds (cache\releases), the cache of uv (cache\uv), catalog, model cards
history\               request log, usage history, benchmark results (bench\, one JSON file per run)
history\chats\<id>.json one saved conversation each (readable by the user only): title, instructions and the other settings, prompts, replies, and thinking; at most 500, kept until the user deletes them
```

Models are **not** under the home directory by default. The user picks a models folder at
first run. Spork can also read other folders in place: the Hugging Face cache, the LM
Studio folder, or any folder the user adds. Spork writes only inside its home directory
and the models folder it manages. It also writes the settings file of another program,
and only after the user applies a previewed change on the Integrations page.

State files are JSON written atomically. Histories are append-only JSON lines with
retention. There is no database (decision D7).

The daemon tries a read of the state file of the fleet again for about one second while
another program holds the file. If it still cannot read the file, it does not treat the
fleet as empty, and it does not start (`state_unreadable`).

The prep state, the engine records, the saved launch settings, the facts and the setup choices never
write over a file that they could not read. They use `store.File`, which refuses a save until a read
succeeds, and it tries the read again at the next use. While one of these files is not read, a change
of it answers 503 `state_unreadable`. A load of a model is refused while the saved launch settings of
the model cannot be read, before anything stops. The facts do not block a load, because a start reads
none of them. A probe of an engine copy stays in memory until the records can be read. The sessions
stay in memory and join the file when it can be read. A damaged file is moved aside as
`<stem>.unreadable-<UTC time><ext>`, except the sessions, the setup choices, the usage days and the
last-use files, which are replaced.
The notifications, the usage of each day and the last use of each model and key follow the same
rule. A held file is read again at the next use, without a wait. A usage day that is not read keeps
its counts in memory until the file can be read. The Doctor check `stores-readable` reads these files,
and the usage days too. It names up to 20 files that cannot be read, and it counts the rest.
An error of a failed write names the file in the home folder and never its full path.

A stop writes the last uses of the API keys that still wait in memory, after the gateway has stopped. It tries a held file for about one second. When the file still cannot be read, it stays as it is, and those uses are lost. A clear of the usage history also deletes a day that was not read, because the person asked for it. A day that another program holds can stay, and the clear then answers an error.

The download list is read again every 2 seconds while it cannot be read. Until then each download route and the delete of a model answer `state_unreadable`.

A download whose side file cannot be read stops and keeps its part file. A damaged side file starts the download from zero.

While the password file exists and cannot be read, no session ends. These answer 503 `state_unreadable`:

- A request with a session of another device.
- A sign-in with the password.
- A sign-in with a live login code of another device.

This machine and the admin token work. A damaged password file counts as no password.

The key file of a ready engine follows the same rule. While it exists and cannot be read, the engine keeps running, its instance has the state `starting`, and the fleet tries the file again every 2 seconds. The key check of a gateway request reads the API key file once and does not wait.

The admin token file is read before the daemon serves. A token file that cannot be read stops the start with `state_unreadable`, and Spork writes no new token. A damaged token file is replaced, and every session ends.

A state file of the fleet that was read and is damaged is moved aside
as `state\fleet.unreadable-<UTC time>.json`, and the instance folders stay until a start
reads a good state file. When the file cannot be moved, the daemon does not start (`state_unreadable`), and the file stays. See decision D110.

### 2.4 The control plane

- REST under `/api/v1`, JSON only, plus one server-sent event stream at
  `/api/v1/events` for live data (vitals, fleet changes, job progress).
- The wire types live in `internal/api/apitypes`. `web/src/api/types.gen.ts` is generated
  from them. CI fails when the generated file is stale.
- Errors use one shape: `{"error": {"code": "...", "message": "...", "detail": {}}}`.
  `code` is stable and machine readable. `message` is for people.
- One route has another error shape. `POST /api/v1/chat/completions` passes a chat of
  the workbench to the gateway and gives the answer of the gateway, so its errors have
  the shape of the OpenAI API, which a chat client reads. A daemon without a gateway
  answers that route with `not_available` in the shape above.
- A request of the control API has 30 seconds to send its body. The chat route has the
  rule of the gateway. The request log shows a reply that broke off after its head as
  502 with the code `reply_aborted`. The gateway logs the same code for a reply that an engine broke off, and `gateway_stopping` for a reply that Spork cut when it stopped. When that reply cannot end with an error event, the request log of the control API shows `reply_aborted`. It sees only the broken connection.
- The control listener binds `127.0.0.1` with the control port. With `control.host` set to `0.0.0.0`,
  `control.lan` true and a workbench password set, it binds every IPv4 address of the machine instead. Without
  a password it binds `127.0.0.1`, logs why, and the settings answer reports `lan_fallback`. `control.host` takes a loopback
  address or `0.0.0.0` only, because the command line reaches the daemon at `127.0.0.1`, which the run file
  names in both cases. A change of the address takes effect at the next start of the daemon. The `Host`
  allow-list names only addresses that the daemon itself holds: `127.0.0.1` with the port, and on every address
  also each private IPv4 address of the machine that the certificate of the authority can name (`tlscert.Permitted`),
  each with the port. A public address and the host name of the machine are no hosts: no certificate names them. The daemon reads
  the addresses at request time and keeps them for 5 seconds. Another program can hold `[::1]` with the same
  port, and the name `localhost` can lead a browser there. So Spork gives no answer under `localhost`: a page
  load is sent on to `127.0.0.1`, and every other request is refused.
- The control listener and the gateway ask Windows for exclusive use of each address and
  port that they bind. Microsoft documents, and the reference machine showed, that
  Windows then refuses every other bind of that address and port. Microsoft documents
  that without the option the answer depends on the Windows version, on the accounts of
  the two programs and on the options of both sockets. On the reference machine a second
  bind by the same account was refused without the option too. Exclusive use covers the
  one address: another program can still bind the same port on all addresses. Microsoft
  documents that such a program gets no connection that is made to the address of
  Spork's listener while that listener is open.
- The daemon takes its single-instance lock before it binds, so a second daemon of the
  same home never waits for an address. Microsoft documents that Windows can keep an
  address with exclusive use taken after its listener has closed, until the connections
  that the listener accepted have ended. On the reference machine a new bind succeeded
  at once in every case that was measured, also with a connection still open and after
  the process that held the listener was ended. For the documented case, a bind that
  finds its address in use tries again for up to 1 second before it reports
  `port_in_use`.
- A size travels as a whole number of bytes, and a time as an RFC 3339 text. The workbench
  and the command line show sizes in the units of Windows: 1 MB is 2^20 bytes and 1 GB is
  2^30 bytes. An amount in GB has one decimal place at most ("96 GB", "19.6 GB"), and an
  amount in MB has none. A size that cannot be right shows as no number at all.
- The `meta` route lists the services that this daemon has. A route of a service that
  the daemon does not have answers 503 with the code `not_available`.
- `POST /api/v1/daemon/stop` takes an optional body `{"wait_seconds": n}`, from 0 to
  3600; without a body the wait is 120 seconds. It answers 202 with the number of gateway
  requests in flight and the wait that applies. A stop request while a stop waits ends
  the wait. The command line follows the count through the field `in_flight` of the
  instances of `GET /api/v1/fleet`.
- Every route under `/api/v1` needs a bearer token, except the ping, the exchange of a
  one-time code and the sign-in with the password. Those three still pass the request checks of section 7.1. The only
  credential is the `Authorization: Bearer` header: the server reads no token from an
  address or from a cookie. The files of the workbench are open, behind the `Host` check:
  they hold no data.
- The command line and the tray send the **admin token** from the home directory. The
  workbench sends a **credential** of its session. A session cannot do what only the admin
  token may do, such as make a one-time code.
- The workbench signs in with a one-time code. `spork open` asks the daemon for a code
  and opens the browser at the address that the daemon gives with it, which holds the
  code in its fragment (`/#code=...`). The fragment of an address reaches no server, no
  server log and no `Referer` header. It stays in the browser history. That does no harm:
  a code works once, and for 60 seconds. The workbench trades the code for a session
  token, turns the token into two keys that the browser keeps without export, and drops
  the token (decision D105). The storage of its origin holds only the public ID of the
  session. There is no cookie (decision D30). A session token is 32 random bytes.
- A device on the network signs in with the workbench password. `POST /api/v1/auth/password` trades the
  password for a session token, as the exchange of a one-time code does. A wrong password and a sign-in while
  no password is set get the same answer after the same work. The route takes at most 5 wrong passwords in a
  minute, for all callers together, and then answers `too_many_tries` with `retry_after` until the minute
  ends. One hash runs at a time. The ping field `password_sign_in` says whether password sign-in is on, so a
  workbench shows the password field only then.
- Spork keeps the password as PBKDF2-HMAC-SHA-256 with a random 16-byte salt and 600,000 iterations in
  `run\password.json`, beside the admin token and under the same access rules. The record names the algorithm
  and the count, so a later Spork can raise the count. `spork password set` and `PUT /api/v1/auth/password` set
  it; `spork password clear` and `DELETE /api/v1/auth/password` clear it. It is in no log, no error and no answer.
- In network mode the listener serves TLS and plain HTTP on the one port, chosen by the first byte of each
  connection (`0x16` is TLS). Plain HTTP is answered only to this machine. A page load over plain HTTP from another
  machine is sent to the same address over `https://` with a 307. Every other request from another machine over plain
  HTTP gets `https_required` (403) and reaches no handler. The listener allows HTTP/1.1 only, and TLS 1.3 at least.
- A session records where it was made: on this machine (a request from a loopback address or from an address
  of the machine) or on the network, and whether it was made over TLS. A session is limited when it was made over
  plain HTTP from another machine, or when its request comes over plain HTTP from another machine. Only a limited
  session gets `local_session_required`. A session made over HTTPS has every right of a session of this machine.
  A session of the network made over plain HTTP before the workbench served HTTPS ends when the session file is
  read. At most 8 sessions come from the network; a new one ends the least recently used of them.
  A session of the network manages Spork, not the machine. Only the admin
  token and a session of this machine, or one made over HTTPS, may change what Spork runs, who can connect, or
  another program's setup.
  Setting or clearing the password ends every session of the network, also when the command line does it
  while the daemon runs: such a session keeps a stamp of the password that it was made under.
- On the network the connection is HTTPS with a certificate from the certificate authority of Spork
  (`run\ca.pem`). The authority is limited by name constraints to private IPv4 addresses and to no host name. The
  leaf certificate names the private IPv4 addresses of the machine and `127.0.0.1`. Spork issues the leaf again on a
  connection to an address that it does not name, and 30 days before it ends. Spork installs no certificate in a
  trust store. The gateway stays plain HTTP.
- The daemon keeps the list of sessions as digests. A digest can make a credential for
  each run of the daemon, so the file is as secret as the admin token. Signing out ends a
  session. A session ends 30 days after its last use, and at the latest 90 days after it
  was made. A session survives a clean restart of the daemon, and its credential does not
  survive it: each start of the daemon makes a new run. A daemon that starts after a daemon that did
  not stop cleanly ends every session, and so does a new admin token. Opening the event
  stream is a use of its session. Holding it open is not. The stream ends with its
  session: the server asks the session list before it writes an event, so no event that
  is published after the end of a session reaches its reader.
- The ping proves that the server knows a secret before a caller sends that secret
  (decision D31). The caller sends a challenge of exactly 32 random bytes. The answer
  holds an HMAC over the challenge and the `Host` value of the request (the host and the
  port, in lower case), under a key that is derived from the admin token with its own
  label. The proof of a daemon on another port does not fit, because the host differs.
  The Go client asks for the proof on every new connection, inside its dialer, so the
  admin token never travels on a connection that was not proved.
- The Go client tells three cases apart, and the command line and the tray keep them
  apart for the user. **No daemon runs**: there is no run file, or the run file is of an
  earlier run of the system, or nothing listens at its address, or the program there fails
  the proof, or the daemon there is shutting down;
  a command can then offer to start the daemon. **No answer in time**: a program holds
  the address and gives no connection in half a second or no proof in two seconds; that
  is most likely a daemon on a machine that is very busy, because the load of a model
  can make the machine page for many seconds, so a command says that Spork does not
  answer at the moment and starts nothing. **The caller's own time ran out**: that says
  nothing about the daemon, and a command treats it like the second case. In the first
  two cases the token was not sent. In the third it can have been sent, but only on a
  connection that was proved.
- The workbench names its session by an ID of 128 bits that is a hash of the digest. It
  asks the ping for the session proof under a key that is derived from the digest, with
  another label. The ping answers with the run challenge of the daemon, which is 32 random
  bytes made at each start and kept in memory only. The workbench then signs the run
  challenge and its host with a third key, the access key, derived from the digest with
  its own label. It sends the result as the credential `Authorization: Bearer <session
  ID>.<signature>`. The daemon finds the session by its ID and checks the signature with
  its own copy of the access key. So a credential works for one run of the daemon and one
  host, and a session proof does not make one. The workbench asks after a page load, after
  a failed request and when the event stream breaks, and it asks again after a refusal
  of its credential. A browser cannot tie a proof to a connection, so this check is
  weaker than the Go client's. It does not cover a daemon that is replaced between two
  requests with no failure in between, nor a request that leaves before the page sees
  the stream break. The workbench keeps the event stream open while the page is shown,
  so that it sees the daemon end at once (D86).
- The two browser keys of a session are HMAC keys that Web Crypto imports as not
  extractable. The workbench keeps them in IndexedDB, where a script can use them but
  cannot read their bytes. Where the page has no Web Crypto, which is plain HTTP at an
  address of the network, the workbench shows the page that offers the HTTPS address.
- The session list lets its holder answer the session proof and make a credential for
  each run, but not sign in with a token. It sits beside the admin token, under the same
  access rules: whoever reads the admin token can do everything anyway.
- The workbench reads the event stream with `fetch`, because the browser's own
  event-stream client cannot send a bearer token. The topics `hello` and `lagged` belong
  to the stream itself: the first event is `hello`, and a reader that fell behind gets
  `lagged` with the number of events it missed.
- The notifications of the workbench are under `/api/v1/notifications`: the list, read and
  dismiss, for one or all. Every change of the list sends the topic `notification`. A new
  notification carries itself, so an open page shows it at once. After a time when the file could not be read, the change `reloaded` tells a page to read the list again. A session of the network
  may read and dismiss notifications.
- The conversations that a client saves are under `/api/v1/chats`. A client saves them through
  these routes. The daemon never reads the chat stream to do it. A PUT carries the revision that it read, and
  a stale one gets 409 `chat_revision_stale`. Every change sends the topic `chats` with the ID
  only. An ID that Spork did not make gets 404 and reaches no path. `chat.keep_history` off
  refuses a new conversation and a save with `chat_history_off`, empties the list, and deletes
  nothing.

### 2.5 The data plane

- OpenAI: `/v1/chat/completions`, `/v1/completions`, `/v1/responses`, `/v1/embeddings`,
  `/v1/models`. Anthropic: `/v1/messages`, `/v1/messages/count_tokens`.
- The gateway routes by the `model` field to an engine process and streams the reply
  through unchanged. It forwards only an allow-list of paths.
- A request for a model that is known but not loaded starts a load when the engine of
  the model is in `gateway.on_demand_engines` (default: Basalt alone), and the request
  waits. Streaming requests get keep-alive comments while they wait. The load unloads
  the model that runs, of any engine, unless it is pinned or answers a request: pin a
  model that must stay. Before the gateway waits for the replies of that model, the
  fleet checks its pin, finds the engine copy, and checks that the copy can load the
  new model (section 6.2).
  A load that this check refuses waits for no reply, and the model that runs takes
  requests all the time. While that model drains, a key of the scope `inference` gets
  503 `model_busy` for it.
- A request for a model of another engine that is not loaded starts, unloads, drains
  and waits for nothing, unless a load of that model runs already, such as one from the
  workbench: then it waits for it. Otherwise it gets 409 with the code
  `model_not_on_demand` at once, also when it asks for a stream, with no `Retry-After`.
  An empty list turns the load on demand off. The Settings page changes the list, and
  the gateway follows it at the next request (decision D44).
- A load on demand that fails answers 503 with the code `model_load_failed`. The error
  object holds the failure class and code of the fleet as `failure_class` and
  `failure_code`, the time as `failed_at`, and one sentence that names no path, host or
  log line. While the fleet remembers the failed load of a model (section 6.2), a request
  for that model gets this answer at once, without `Retry-After`, also when it asks for
  a stream, and nothing is loaded or unloaded.
  A refusal for a pin has the class `model_pinned`, no `failed_at` and no `Retry-After` (D126).
- `/v1/models` lists the loaded model, of any engine, and every model that the gateway
  loads on demand, each with its real context length. A key of the scope `inference`
  cannot list the models.
- Each entry of `/v1/models` states the facts that a harness needs, in the keys that
  OpenAI-compatible servers, gateways and harnesses read. The keys of an earlier Spork
  keep their names and their types. A fact that Spork does not know is left out, never
  sent as 0 or null.
  - `context_length` and `context_window`, the same number: the context that a request
    gets. That is the context of the instance when the model is loaded or loading (never
    more than the context that its start sent); else the saved context setting; else the
    context of the model files, which a start with no settings gets (section 6.1).
  - `max_output_tokens` and `max_completion_tokens`, the same number: the longest reply.
    It is the owner's value when that is below the known context. Else it is a quarter
    of the context and at most 32,768 tokens, and when that is 0 the key is left out.
    When the context is not known, the owner's value is stated as it is.
  - `architecture`: `input_modalities` `["text"]`, or `["text","image"]` for a model that
    takes images, and `output_modalities` `["text"]`.
  - `top_provider`: `context_length` and `max_completion_tokens`.
  - `reasoning`, true or false, only when the owner set it. When it is true,
    `supported_parameters` is `["reasoning"]`, and `reasoning_levels` lists the levels
    that the owner set. Spork does not know whether an engine serves tool calls, so the
    list never names `tools`.
- The owner sets the longest reply, images, reasoning and the reasoning levels of each
  model on the Models page (`GET/PUT/DELETE /api/v1/models/{id}/facts`), kept in
  `state\model-facts.json`: at most 512 models and 256 KiB, the oldest change leaves
  first. They change no launch setting. The list reads every fact at each request, so a
  saved fact, a saved launch setting, a load, an unload and a scan of the library show
  at the next request (decision D47).
- The gateway strips the client's credentials and adds the engine's own key. It passes only the query name `beta` on.
- The gateway counts the requests in flight of each instance, those of the workbench Chat
  and the bench included. A request that waits for a load is not in the count. The fleet
  snapshot of an instance carries the count as `in_flight`. An event of a new count goes
  out at most once a second for each instance, and the last count always goes out. The
  workbench shows "Answering N requests" on the ticket of the instance.
- While the daemon stops, a request for a model gets 503 with the code `gateway_stopping`
  and `Retry-After`. `/v1/models` and `/health` still answer, and no load on demand
  starts. A request that waits for a load gets that answer at once. A reply that the stop
  cuts ends as its API ends an error: a stream gets a last event with an error object
  after its last whole event (a `data:` line in the OpenAI APIs, `event: error` in the
  Anthropic API, both with the code `gateway_stopping`); a reply of which no byte was sent
  gets 503 with the code; any other reply loses its connection. The gateway holds the
  bytes of a stream event until its blank line, so the last event never splits an event
  of the engine. An event longer than 1 MiB passes as it arrives, and a cut then ends that
  stream without the last event. The log line of a cut request names the instance, the
  route and the age of the request.
- On loopback the gateway holds both loopback addresses, `127.0.0.1` and `[::1]`, with
  its port. Clients are set up with `localhost` more often than with an address, and a
  client may pick either one. No other program can then answer for that name while the
  gateway runs. The gateway does not start when another program holds one of the two. A
  machine without IPv6 has only the first. The gateway asks for exclusive use of both and
  binds with the same short retry as the control listener (section 2.4).
- With `gateway.lan` true the gateway can bind an address that other machines reach: one
  IP address of the machine, or every address (`0.0.0.0`). On every address it also
  holds `[::1]`, so the rule for `localhost` above still holds. Its `Host` check then
  admits `127.0.0.1`, `[::1]`, `localhost` and each unicast address of the machine's
  interfaces at the time of the bind, each with the port. It admits no link-local
  address and no host name: clients use an IP address. The `Origin` check admits the
  same hosts. Keys come later (section 6.3).
- The workbench can move the gateway to another address or port while the daemon runs.
  The daemon binds the new address first. When that fails, the old listener stays and
  the error has its code. When it succeeds, the old listener takes no new connection,
  and its requests get 10 seconds to end. A new address can overlap the old one on the
  same port, as `0.0.0.0` overlaps `127.0.0.1`. Then the daemon closes the old listener
  first, and binds the old address again when the new bind fails. The config file is
  written only after a bind that worked. A loaded model stays loaded.
- A request body has at most 64 MiB, also on the chat route of the workbench. It gets 30
  seconds, plus the time that its received bytes take at 64 KiB per second. A body from
  which no byte arrives for 30 seconds also ends. A chunked body is read in steps of at most
  64 KiB, and each step has those 30 seconds. A step is one read of at most 64 KiB, and it can end before that when less has arrived. In each case the
  gateway answers 408 with the code `request_timeout`.
- The gateway holds a body once, in chunks, and frees each chunk when it has sent it to
  the engine. All bodies together have at most 256 MiB. A body larger than 1 MiB can use
  224 MiB of that. The other 32 MiB is a part that such a body cannot use. Over the limit
  for its size, a request gets 503 with the code `gateway_busy`. A request that waits for a load, or for a
  replacement of the model, holds its body for the whole wait, and the body counts against
  the 256 MiB. A replacement can wait up to 30 minutes.

## 3. Machine layer

### 3.1 Identity and memory

Spork reads, and never guesses:

- The device (maker, model, firmware version), the SoC, Windows build and architecture.
- The GPU name, the driver version, and **the GPU memory share**: the amount the
  firmware gives to the GPU, as the driver reports it.
- Windows-visible RAM, available RAM, the commit charge and limit, and the page file.
- The power source, the power mode, and the sleep and display timeouts.
- Disks: free space and which disk holds the models.
- On Linux: total and available RAM and swap from `/proc/meminfo`, and the free space of a disk from `statfs`. The commit numbers are null unless the system enforces its commit limit.

The memory share is set in firmware (through the OEM tool or the NVIDIA app). Spork cannot
change it. Spork explains the trade and links to the right tool.

### 3.2 Guards

| Guard | Rule |
|---|---|
| **Sleep guard** | While a model is loaded or a long job runs, hold a system-required power request with a reason that `powercfg /requests` shows. Hold a display-required request only in the last 45 seconds before the display would turn off, so the screen saver and OLED care still work. Release everything when nothing is loaded. |
| **Throttle guard** | Turn off Windows power throttling (EcoQoS) for the whole engine process tree. Check again while the engine lives, because engines start new processes after they are ready. |
| **Lid and suspend** | The sleep guard does not cover the lid or the power button. Spork watches for them, warns before the user relies on them, and can stop the engines when the lid closes (opt-in). |
| **Process ownership** | Spork stops only processes it started, checked by process ID and creation time. It reports engines started by other tools and counts their memory, and never stops them. |

### 3.3 Doctor

A check is a small unit with an ID, a title, a run function and, when it makes sense, a
fix. A finding has a status (`ok`, `info`, `warn`, `fail`), a one-line summary, an
explanation, and the evidence it used.

- Checks never change the machine.
- A fix states what it changes, needs a confirmation, records the previous value in the
  undo journal, and can be undone.
- The grade (A, B or C) is a summary of the findings. It is a prompt to look, not a score
  to chase. Every deduction links to its finding.
- `spork doctor` prints the same findings. `--json` is stable for scripts.
- On Linux, Doctor leaves out the checks of facts that Spork reads only on Windows: the page
  file, the network adapters, the Visual C++ and WebView2 runtimes, the memory limit of WSL,
  and the table of ports of other programs.
- Doctor does not check or change power settings (D51). The guards of section 3.2 act
  while a model runs and change no power plan.
- The undo journal can hold an entry of a fix that Doctor no longer offers: a retired fix.
  A full run of the report shows each such entry as an `info` finding in the Spork group,
  with its undo. Doctor never previews or applies a retired fix, and
  `spork doctor --undo <id>` puts its old value back.

## 4. Engine layer

### 4.1 The contract

An engine adapter answers these questions and does nothing else:

| Question | Method |
|---|---|
| Which installs of this engine are on the machine, and are they healthy? | `Probe` |
| What can this build do? | `Capabilities` (read from the build itself: its flag table or help text, never from a version number alone) |
| Which model formats can it serve? | `Formats` |
| Which settings exist, which does Spork own, and which does it refuse? Which setting is the context length, and does the cache of the engine grow with the conversation? | `Schema`, `ManagedKeys`, `RefusedKeys` |
| How do I start this model with this recipe? | `Plan` returns the executable, arguments, environment, working directory, and files to write |
| Is it ready? | `Ready` (per engine: Basalt answers 200 before the load starts). It also says whether a chat request can turn the thinking of the loaded model off. |
| How fast and how full is it? | `Metrics`, normalised to one schema |
| How do I stop it cleanly? | The stop rule in the plan: how long to wait after the request before the process tree is ended. It is data, so the fleet saves it and can use it after a daemon restart. |
| Why did it end? | `ClassifyExit`, from the exit code and the end of the log |

Rules that every adapter obeys:

1. The host, the port and the API key are **managed**. Spork appends them last, so no
   recipe can move the listener or change the key.
2. The key never appears on a command line. It goes through the environment or a file
   that only the user can read.
3. A recipe key that would open another listener, load a script or a config file, or
   turn on a mock mode is refused.
4. One engine process serves one model.
5. An option of a build that the adapter has not sorted is **closed**. An adapter sorts
   each option that it knows into a class. Some classes are open to a recipe, such as a
   setting of the schema. The others are closed, such as an option that Spork sets
   itself, a refused option, and an option that is left out on purpose. A
   build can add an option, and a new option can open a listener or load a file. So an
   option reaches a recipe only after a release of Spork has sorted it. The adapter
   counts the options of a build that are not sorted, so a new build shows what a later
   release has to look at.

An adapter lists every spelling that its engine accepts for a managed or refused flag,
aliases and negated forms included. Where an engine takes the first occurrence of a flag,
that list is what refuses a second spelling, because rule 1 protects only where the last
occurrence wins.
The same holds for environment variables that an engine reads as flags.

An adapter can name the program files that hold the architecture names of a copy, and names
that every release holds. Spork reads the files and runs nothing. It trusts the files only when
one of them holds every one of these names, each as a text of its own. A name that is then absent
from all files means that the copy cannot load the model. Every other result means that Spork
cannot tell.

Adapters are held in a registry that the daemon builds. There is no global registry, so
a test builds its own with the fake engine alone. Every adapter passes one shared
contract test (`internal/engine/enginetest`).

### 4.2 Installations

An installation is one copy of one engine version.

- **Managed**: Spork downloaded it into `engines\<engine>\<version>`. Spork may update and
  remove it.
- **Adopted**: the user pointed Spork at a copy that already exists. Spork reads it and
  runs it, and never changes or removes it.

Each engine follows one repository, which `engines.repos.<engine>.repo` names: `owner/name` for GitHub, or
`https://host/owner/name` for another forge with the release API of Gitea and Forgejo. Empty means the default
repository of the engine: `jesdga95/basalt`, `ggml-org/llama.cpp` or `devjeonghwan/vllm-for-rtx-spark`. Spork
takes HTTPS addresses only, and an address with a user name or a password is refused. The install reads the
setting at each call, so a change takes effect at the next read of the releases, with no restart.
`GET` and `PUT /api/v1/engines/{engine}/repository` read and change it; a change needs the admin token or a
session of this machine. A **channel** holds what an install needs to know of one engine; the repository comes
with each call. The install steps for each engine are in field-notes.md. In short:

| Engine | Source | Verification | Extra steps |
|---|---|---|---|
| Basalt | Release archive and a signed manifest | Signature of the manifest with the pinned public key, then SHA-256 of the archive | On Windows on Arm, cuBLAS libraries beside the binary from a known copy or NVIDIA's pinned archive; on Linux, the system cuBLAS libraries, which Spork does not download; a Python environment made with `uv sync --locked`; the engine's own `doctor` |
| llama.cpp | Release archive, and for upstream a runtime archive of the same CUDA version | GitHub digest (upstream) or the publisher's checksum file (Unsloth) | CUDA runtime libraries beside the binary, from the runtime archive (upstream) |
| vLLM port | Release archive with a wheel | SHA-256 of the wheel from the archive | A Python 3.13 Arm64 environment made with `uv`; packages from the NVIDIA index |

A release is **verified** when its manifest carries a valid signature of a key that Spork pins. Today that is
Basalt from its default repository, or from a mirror that serves the same signed files. Every other release is
**unverified**: its checksum proves that the download is complete, and it does not prove who published it. Spork
installs an unverified release only from a repository that the owner accepted. `engines.repos.<engine>.accepted`
holds that repository, and it counts only while it equals the repository that Spork follows, so a change of the
repository asks again. The install refuses an unverified release from a repository that is not accepted with
`repository_not_accepted`, and a release without a checksum with `checksum_missing`, before it downloads the
archive. From its default repository Basalt still needs the signature: acceptance does not relax it.

Spork provides `uv` itself (one verified download) and never uses the system Python. On Windows on Arm,
it gets the cuBLAS libraries of Basalt from NVIDIA itself when no copy on the machine has them. On Linux,
Basalt uses the system cuBLAS libraries, and Spork does not download them.

Spork installs Basalt from any repository. It installs llama.cpp and the vLLM port from the repository that their
settings name. The vLLM port is not signed (D65), so its install takes the digests of the release API, checks the
wheel inside the archive, and checks the requirement files before any `uv` command runs. The Python environment
needs 4 GB for Basalt and about 10 GiB for the vLLM port, an estimate until its hardware run. An install is a job
of these steps, each with a stable failure code:

1. Read `release.json` of the release from the repository, and `release.json.minisig` when the release has one.
   From the default repository the signature of the pinned key must be valid. From another repository a valid
   signature makes the release verified, and otherwise the manifest is read as a list of checksums and the release
   is unverified. A valid signature must have the trusted comment `basalt v<version>`, and the manifest must name
   that version and its tag, so a mirror cannot serve an older release in place of the one asked for.
2. Check the free space (twice the archive, plus the Python environment of the engine: 4 GB for Basalt) and the driver:
   branch R616 or newer on Windows on Arm (FN-32), otherwise the minimum of the manifest. The driver
   version comes from the machine profile. A version that Spork cannot read is a warning.
3. Download the archive and check its size and SHA-256 from the manifest before the file gets its
   name.
4. Unpack it in the install staging folder under the limits of the unpack, and check the layout: one
   top folder with the platform launcher (`bin\basalt.exe` on Windows, `bin/basalt` on Linux),
   `pyproject.toml` and `uv.lock` (FN-44). Extra archives are unpacked beside the program, and the
   channel checks the complete copy.
5. On Windows on Arm, put `cublas64_13.dll` and `cublasLt64_13.dll` beside the program. A healthy copy that Spork knows
   lends them first, the default copy first, so an update needs no download. When no copy has them,
   download the `libcublas` archive that Spork pins for the platform from NVIDIA's CUDA
   redistributables: the address, the size and the SHA-256 from NVIDIA's manifest, of the CUDA release
   that the Basalt archive names. Check its size and SHA-256 before the file gets its name. Unpack only
   the two libraries and NVIDIA's licence file (as `LICENSE-cublas.txt`), each under a name that Spork
   gives, never a path from the archive, with every entry checked as the unpack checks it. Check the
   size and the SHA-256 of each file against the pin. Only Windows on Arm is pinned. On Linux,
   Basalt skips this step and its doctor checks the system loader instead; a missing library ends
   the install with `cublas_not_found`. Record the SHA-256 of each file and the folder or
   the address that they came from, and for a download the package and the SHA-256 of the archive.
   Before an install starts, the Engines tab of the Models page says that the install can download NVIDIA software
   under NVIDIA's licence, and links the licence. The releases answer names that licence in
   `libraries_licence` only when an install of the engine can download libraries on this system.
6. Get the pinned `uv` into `tools\uv\<version>` once, checked by its size and SHA-256. Its ZIP or
   tar.gz archive can hold the program in one top folder, which the pin names. The hash of its
   program is checked again before each use.
7. Move the copy to `engines\basalt\<version>` with a marker file in it, and run `uv sync --locked`
   there. A virtual environment holds absolute paths, so it is made in the folder where it stays
   (FN-44). `uv` gets only the system variables and the proxy settings, its cache in `cache\uv`, and
   only managed Pythons in `tools\python`; it reads no config file of the user.
8. Run `basalt doctor --json` in the copy with a port that the system chose free, so the check
   touches no port that a running engine holds. A failed check fails the install.
9. Add the folder to `engines.dirs`, record the copy as managed with the repository, the tag, the commit, the
   SHA-256 of the archive, the source of cuBLAS and the version of `uv`, and remove the marker. With
   `make_default` the job then makes the copy the default.

A failed or cancelled install removes the staging folder and the version folder. A start of the
daemon removes the staging folder and every version folder that still holds the marker and has no
record. One install of an engine runs at a time, and a job does not survive a restart. Starting or
cancelling an install needs the admin token or a session of this machine, because an install runs
downloaded code.

The removal of a managed copy deletes its folder, only when the folder is
`engines\<engine>\<version>` inside the home, also after links are resolved, and only when the copy
is not the default. Spork never deletes an adopted copy. The folder goes first, and the record
leaves only after it: a failed delete keeps the record, so the owner can remove the copy again. A
folder that is already gone counts as deleted. No remove runs while an instance runs from the copy
or while an install into its folder still runs. Every remove needs a session of this machine, also the
remove of a registered copy, which only forgets it.

### 4.3 Updates and rollback

- Spork reads the release feed of the repository of each engine that it can install 2 minutes after the daemon
  starts and then once a day, while `updates.check` is true, which is the default. A saved
  answer younger than a day serves the check without a request (D48). The Settings
  page turns it off and shows when the last check ran. With it off, no request leaves the machine
  for it, for any repository. The Engines tab also reads a feed when the user asks. A read of the releases without
  that request answers from the cache and sends nothing.
- The same check reads the release list of `bambash/spork` in a release build, with the same cache and the same
  switch. A build from source sends no request for it. The newest release that is not a draft or a pre-release, by
  version, raises `spork_update` with the running version, the new version and the address of its release page,
  which Spork builds itself. A newer release replaces the notice. The daemon resolves the notice at its start when
  it runs that version or a newer one. Spork never installs itself (D59).
- `newer` and the update notification compare a release only with a default copy of the same repository. A managed
  copy records the repository that it came from; a record without one came from the default repository of its
  engine. When the default copy comes from another repository, or is a copy that Spork did not install while the
  engine follows another repository than its default, the Engines tab offers the latest release (`latest`) and the
  check raises no notification. A copy that Spork did not install compares by version with the releases of the
  default repository, as before. Within one repository, two tags of three numbers order by number, and other tags
  order by the time of publication.
- A release that is newer than the default copy, is not a pre-release, has an asset for this machine and the files
  that hold its checksums, and is not installed yet raises the notification "Update <engine> to <version>"
  (section 8). For a repository that is not accepted, the notification opens the Engines tab and installs nothing.
  The same release raises it once. A check that fails raises nothing.
- The button of that notification is the confirmation. It installs the release **beside** the
  current version and makes it the default when the install ends well. Nothing is stopped: a model
  that runs keeps the copy it started with until it is loaded again, and the notification that
  follows says so. The Engines tab offers an install without the switch. "Update" on the Engines tab
  installs the newest release and makes it the default in one click; "Install" leaves the
  default alone (decision D46 and D48).
- The previous version stays until the user removes it. Rollback is a switch, not a
  download.
- A recipe records the engine version it was last verified with. Spork says so when the
  default version differs.

## 5. Model layer

### 5.1 Library

- **Roots**: the managed models folder plus any folder the user adds. Spork scans roots,
  never the whole disk.
- **Formats**: a Basalt pack (header and `meta` section), a GGUF build (one file or a
  complete split set, plus projector files), a safetensors checkpoint (`config.json` and
  weight shards).
- **Family and variants**: the same model in several formats or quantisations is one
  family with variants. The user picks a family; Spork proposes the variant and engine.
- **Draft models**: a file whose architecture is a draft head for speculative decoding is a
  draft (D80). `GET /api/v1/models` gives every model the kind `model`, `draft`, or `other`. A draft
  stays in the library and can be deleted, and Spork never loads it alone.
- **Files of an unknown type**: a GGUF file whose `general.type` Spork does not know has the
  kind `other`. `GET /api/v1/models` lists it with that type, so a person can delete it. The
  model source of the fleet leaves it out, so no start, no load on demand, no fit check, no
  recipe, and no answer of `/v1/models` holds it. Projectors and adapters stay out of the list.

### 5.2 Fit

A model has to pass several limits. Spork computes each one and reports the binding one.

| Limit | Source |
|---|---|
| GPU memory share | weights on the GPU + context cache + engine overhead |
| Windows RAM | what the engine keeps in RAM, plus the floor the engine needs free |
| Page-locked RAM | the driver refuses to lock more than part of Windows RAM |
| Commit limit | GPU allocations and locked RAM count against RAM plus page file |
| Disk | the files, plus caches the engine builds |

Labels: **fits**, **tight**, **streams from disk** (runs with part of the model read
from the SSD, with the measured speed), **will not fit**. Each label shows its arithmetic.
Where the engine can plan a load itself (Basalt `--gpu-plan`), Spork uses the engine's
answer when the GPU is free.

On Linux the GPU memory, RAM, and disk limits apply. The commit limit applies only when the system enforces it (`vm.overcommit_memory` 2), and it then never passes, because the share of the GPU allocations is not measured. The page-file rule never runs. The driver's limit on locked RAM is not measured on Linux, so a load that locks RAM, such as every Basalt load, is at most tight. The fit model does not count swap: a load that needs it is tight at best.

Basalt sizes its RAM tier itself when no cap is set. The fit model then leaves the tier unknown, and the label is at most tight. One case is measured: one pack of 61.9 GB loaded at the 80 GB split with no cap, and its weights fit on the GPU (FN-46). The rule extends this to smaller packs with the same conditions. The fit model counts the tier as the most RAM that a recorded load locked, as a soft term, so it can make a label tight but never will not fit. A resident cache keeps the tier unknown.

The disk limit reads the disk of the models folder and the disk of the home folder, and counts the one with less free space. A disk with no reading is left out. The place of an engine's cache is not recorded, so either disk can hold it.

`GET /api/v1/catalog/fit` rates the catalog variants before a download. It uses the machine reading, the proposed settings, and the rules of the library labels, and it treats the files as on the disk. The setup page compares the download size with the free space of the models disk by itself. The setup page shows the label, and a pick that will not fit is not the first pick while another one can be downloaded.

The Discover tab shows the label on each card and reads the numbers of a card when a person opens them. A label that the daemon cannot give reads as not known, with the reason. The label covers memory only, and it changes neither the order of the cards nor their download.

`GET /api/v1/catalog/fit/{id}` returns the verdict of one variant with its arithmetic, from the same rule. Both routes can search for an engine copy that is not kept. One search runs at a time, a search that finds none stands for 10 seconds, and a request that waits stops with its context.

### 5.3 Catalog and rules

Model knowledge is **data, not code**: a versioned catalog with a schema.

- An entry names a family, its variants, where to download them, the engine and recipe
  defaults, the memory facts, measured speeds, and the provenance of each claim
  (device, memory share, driver, engine version, date).
- The memory facts of a variant are its context length and cache shape, as the metadata of its files states them. A variant without them gets no label before a download.
- A rule matches on architecture, quantisation, engine and engine capabilities. It sets
  recipe values and gives the reason. Each rule says whether it was verified on hardware.
- The catalog ships inside the binary. A newer signed copy can be fetched. A broken
  refresh never replaces a working catalog.

### 5.4 Hub

Spork talks to the Hugging Face HTTP API directly. Downloads use range requests, resume
after a stop, check free space first, and verify the SHA-256 that the Hub publishes. The
token is read from the standard locations. Spork never prints it, logs it, or puts it on
a command line.

## 6. Serve layer

### 6.1 Recipes

A recipe is the launch settings for one model on one engine: the values a rule proposed,
the values the user changed, and the reason for each. Spork renders a recipe to the
engine's own form (arguments, a config file, environment) and shows that form before the
start.

Until recipes exist, Spork keeps the launch settings that are saved for each model in
`state\model-settings.json`: at most 512 models and 1 MiB, and the model whose settings
changed longest ago leaves first. A save is checked against the schema of the engine, as a
start is. When the daemon reads the file, a saved value that the engine no longer takes
stays in the file, a start leaves it out, and the settings route reports it. An entry that
holds only the ignore flag of the proposal counts toward these caps, like any other entry.

Every start follows one rule, whether it comes from the workbench, the command line or the
load on demand of the gateway:

1. A start that names settings uses those, and nothing of the saved settings or of the
   proposal.
2. A start that names none uses the saved settings of the model.
3. A start that names none, for a model with no saved settings, uses the values that Spork
   proposes for the machine and the model, unless the owner ignores the proposal.
4. When the settings then hold no context length and the model states one, Spork sets the
   context length to the full context of the model, but only on an engine whose cache grows
   with the conversation, so that the full context costs no memory at the start. Basalt is
   such an engine. llama.cpp and vLLM already use the context of the model when the setting
   is left out, and they keep their own behaviour.

The instance says where each of its settings came from, and which saved values it left out.

A setting of type `json` holds one JSON object within the bounds of its spec: a size, a depth,
a key count, and either the keys it allows or a key pattern with denied keys. A setting of type
`path` holds an absolute folder. The start writes each `json` value in canonical form into the
config file, and checks each path against the model folders. Until the fleet passes those folders
to the plan, a start refuses every path setting with `option_path_refused`.

**Proposed settings.** Package `recipe` holds the rules as data. A rule names an engine, one
setting, the field note that proves its value, and whether the value was measured on the
reference machine. It reads the machine profile and the model, and proposes a value only when
the machine verdict says RTX Spark, tested device or not. A rule is silent when the build of the
engine does not offer its setting or refuses its value. A rule never sets the context length:
rule 4 owns it, on every machine. Two rules may set one setting in disjoint bands; the first
that gives a value wins. A start reads the machine profile only for an engine that a rule
covers. The daemon also reads it once in the background when it starts, so the fit check has
a kept profile. The fit check never reads the machine itself.

| Rule | Setting and value | When | Field note |
|---|---|---|---|
| `basalt-resident-budget-ram30` | `resident-budget-gib` 8 | Windows sees from 29 GiB to 32 GiB (96 GB to the GPU); every Basalt pack | FN-46 |
| `basalt-resident-budget-ram46` | `resident-budget-gib` 16 | Windows sees from 45 GiB to 48 GiB (80 GB to the GPU); a Basalt pack whose size on disk is larger than the GPU share | FN-46 |

Every other split gets no proposal, because no cap was measured there: Windows RAM under
29 GiB, from 32 GiB to 45 GiB, and above 48 GiB. At the 80 GB split a pack that fits the share
gets none either: it loaded without a cap.

The settings route of a model (`GET /api/v1/models/{id}/settings`) gives the proposal: each
value with its rule, its note, whether it was measured, and what it replaces; or the status that
says why there is none (no rule, not an RTX Spark, an unknown machine, a model that Spork cannot
read). The settings form shows each proposed value beside its field. The owner puts the proposal
into the form, or ignores it (`PUT /api/v1/models/{id}/settings/proposal`). The choice is kept
in `state\model-settings.json`. A save with at least one setting keeps it. A save with no setting
removes the saved settings and the choice, as a clear does (decision D56).

### 6.2 Fleet

States: `queued → starting → loading → ready → stopping → stopped`, and `failed` with the
classified reason and the log tail.

- **One load at a time.** A second load gets 409 `busy`.
- **Replacing the loaded model.** A start can name the loaded instance in `replace`. The fleet checks the model, the settings, the pin, and the fit first, and answers with an instance in the state `queued`. The gateway then sends the old model no new request and answers `model_busy`. When the replies in flight end, the fleet plans the new start, unloads the old model, and loads the new one.
- A cancel before the unload unloads nothing. A cancel with `while=queued` after the unload has started stops nothing, and the new model loads. A plain stop still ends the load, and then no model is loaded (D124). After 30 minutes of waiting the load fails with `replies_running`, and nothing is unloaded. A pinned model needs `replace_pinned`. A failed load brings nothing back, and `replaces.unload` says whether the old model was unloaded. A queued load is not in the state file (D104).
- **Prep runs alone.** While a prep job is reserved or runs, or the converter of an ended job may still
  run, the fleet starts no engine. A start gets `prep_job_running` with the job as `job`. A load on
  demand gets a failed load of class `prep_running` at once, and nothing stops. A swap reserves its
  start before it stops the old model. A prep job asks the fleet again before its converter starts, and
  ends with `prep_model_loaded` when an instance may run or a start is under way (D63, D74).
- **Converter group**: the converter of a prep job starts in a group of its own, as an engine does (D81). When it ends or the job is canceled, prep ends what the group still holds, before it verifies the pack or removes the work folder. A process that cannot be ended fails the job and is named in its message. It counts as a running conversion while the system reports it alive (D74). The state file keeps the boot ID of Linux with the converter. A converter of another boot has ended, and Spork asks and stops nothing. Without a known and equal boot ID on Linux, a later daemon (one that reads the record after a restart of Spork) leaves the process alone, logs its ID, and counts it as a running conversion while it runs. The daemon that started a converter stops it on a cancel.
- **No draft alone.** A start or a swap to a draft model gets 409 `model_is_draft` with the
  model as `model`. The fleet refuses it before it reserves the place, so nothing stops (D80).
- **No model that the copy cannot load.** A start or a swap to a model whose architecture the
  engine copy does not know gets 409 `model_not_supported`, before the fleet reserves the place,
  so nothing stops. `ignore_unsupported` in the start request skips the check. A load on demand
  never skips it (D101).
- **Admission** uses the fit model with live numbers. An engine that sizes itself to the
  whole GPU is exclusive. Memory used by processes Spork did not start is counted.
- **Eviction**: least recently used first, never a pinned model, never a model with a
  request in flight.
- **Load on demand** of the gateway loads only models of the engines in
  `gateway.on_demand_engines`, Basalt by default. It unloads the model that runs, of any
  engine, by the eviction rule above, so a pin protects a model that must stay. The pin
  is checked before the gateway waits for replies, and again in the swap.
- **Idle unload**: one idle time for every model, off until the user sets it on the Models page. A request in flight counts as a use. A pinned model is never unloaded for idleness and never evicted; a person can still unload it. The fleet names the reason of a stop that it made by itself.
- **Re-attach** after a daemon restart: a ready engine is taken over when its identity is
  proven, its adapter exists, the fleet's own key file reads, and the engine answers as
  ready on its port. The process ID and the creation time must match the state file. On
  Linux the boot ID must match too, and the program may then differ, because a launcher
  can replace itself with another program (D91). Without a boot ID, as on Windows, the
  program name must match. With another boot ID, the process of the record ended with the earlier run of the system, so Spork asks and stops nothing and shows the instance as stopped (D91). The question to the port comes after the identity check. A
  process whose identity does not match is left alone. When a process of the record still
  runs and is not proven, the instance ends with the code `left_running`. Its message gives
  the process ID, the program name and the way to end it. On Linux, a stop of a recorded
  process needs a known and equal boot ID, and Spork signals no process on its ID and start
  time alone. The fleet waits for the end of a left process and then removes the warning. A
  left process does not keep the place. A take-over on Linux without a boot ID saves the one
  of now. A key file that exists and cannot be read is not a failed check. The instance waits in the state `starting`, holds the place, and gets no request. When the file reads, every check runs again from the first one. A proven engine that fails a later check is stopped, and a missing key file is such a failure. Idle unload counts from
  the take-over at the earliest.
- **Engine groups** (D81): every engine starts in a group of its own, a job object on
  Windows and the process group of its first process on Linux. When the first process
  ends, the fleet ends what the group still holds. A group that is not proven empty keeps
  the place taken until a stop proves it empty.
- **Recorded processes** (D95): the state file also names the processes that the first
  process of a ready engine started, 64 at most. The fleet reads them when the model is
  ready, at a take-over, and when the daemon closes. When the first process ended while no
  daemon ran, the next daemon ends each recorded process that still runs. It signals a
  process only when the process ID and the creation time match. On Linux the boot ID must
  also be known and equal. Every other process is left alone, the instance ends with
  `left_running`, and the log says so.
- A failed start is classified (out of memory, missing library, bad setting, port in
  use, crash) and the user gets the next step, not only the log. The fleet stores an advice
  with the failure: the cause, the next step, one action, and the indexes of the log lines
  that are expected noise (FN-55). A refusal of `launch_refused` or `no_free_port` carries
  one too.
- **A swap that fails.** A load on demand unloads the ready model in its place (stop
  reason `swap`). When the new model fails before it is ready, the fleet starts the
  unloaded model again with the launch settings that its instance ran with, sent as named
  settings, so a change of the saved settings does not change them. It does so once, only
  for a load on demand, and only when no other start took the place in between. The
  instance that comes back has the start reason `swap_failed`; an instance of a load on
  demand has `on_demand`. The gateway request that caused the swap gets its failure answer
  without waiting for the model to come back. A load that a person starts in the workbench
  or with the command line brings nothing back.
- **A failed load on demand is remembered**, in memory only, by model: the failure class
  and code, the time, and what the load depended on: the stamp and the size of the model
  files as the library last read them, the engine copy (program and version), and the
  launch settings. While these stay the same and the failure is younger than 15 minutes, a
  load on demand of the model starts and stops nothing. Only a failure that repeats marks
  a model: the engine ended, or reported a failed load, before the model was ready, and
  the class is not `port_in_use`. A readiness timeout, a stop and a busy fleet never mark.
  A load on demand whose start the engine adapter refuses before a process starts marks the model too.
  A start from the workbench or the command line always tries; a start that becomes ready
  clears the mark; a restart of the daemon clears all marks. The fleet keeps 256 marks at
  most, and the oldest leaves first.

### 6.3 Gateway

- Keys: named, shown once, stored as a salted SHA-256 hash. A key is `spork_` and 32
  random bytes, sent as `Authorization: Bearer` or `x-api-key`. The scope `inference`
  reaches a loaded model; `inference+models` also lists the models and loads one on
  demand. While no key exists, a request on loopback needs none. Once a key exists,
  every request but `/health` needs one. The workbench Chat uses the internal handler
  and needs no key.
- Loopback by default. Binding an address that other machines reach needs the switch
  `gateway.lan`, which the Settings page sets with the address, and at least one key
  (decision D37). A save of such an address without a key is refused. A start with such
  an address and no key binds `127.0.0.1` and says why. The last key cannot be revoked
  while the gateway address is such an address.
- The request log keeps numbers only (time, model, tokens, timings, cache hits, status).
  It keeps no prompt or reply text.

## 7. Security and privacy

### 7.1 Threats Spork defends against

| Threat | Defence |
|---|---|
| A web page in the user's browser calls the admin API or the gateway | Host allow-list, Origin check, JSON-only bodies, no CORS headers. The admin API also needs a bearer token, which a browser never sends on its own |
| Another user on the same machine | The admin API needs a token. The token file, the session list and the key files are readable by the owner only. The control listener and the gateway hold their addresses with exclusive use, so no other program shares an address with Spork while Spork runs. The workbench keeps its session in browser storage, which is scoped to the port, and not in a cookie, which is not |
| Another program that takes Spork's port after Spork has stopped | The command line and the tray prove every connection before they send the admin token. The workbench asks for a proof after a page load, after a failed request and when the event stream breaks. A credential works for one run of the daemon, so it ends with the run. Every session ends when the daemon did not stop cleanly, and each one 30 days after its last use |
| A script injected into the workbench | The workbench shows model cards, logs, file names and model output as text: no raw HTML, and no HTML from Markdown. As a second line, the content security policy allows scripts, styles, fonts, images and connections from the workbench's own origin only. It allows no inline script, no inline style, no worker and no form target. The API server sets it on every answer that it writes, and a browser check runs every page and the sign-in pages that it can reach under it. The Go HTTP library answers a malformed request or too large headers before the API server runs. Those answers carry no policy. They are fixed plain text and hold no document |
| A machine on the network | The control listener binds the network only with `control.host` = `0.0.0.0`, `control.lan` true and a workbench password (D40). It then answers only under the addresses of the machine, over HTTPS only (D61). A device signs in with the password, with at most 5 wrong tries a minute. A session made over plain HTTP from the network is limited and ends at the first start after the change. A session made over HTTPS has every right of a session of this machine. The gateway binds the LAN only with `gateway.lan` and at least one API key, and then every request but the health check needs a key (D37) |
| A secret in a process list or a log | Keys travel by environment or by file. Logs and errors are scrubbed |
| A tampered download | Signature or SHA-256 before anything is unpacked or run |
| A request that makes an engine read local files | Engines are told to treat gateway traffic as remote |
| A recipe that injects arguments | Key allow-list, managed keys, plain scalar values only |

### 7.2 What Spork does not defend against

- Software that already runs as the same user. It can read the same files Spork can.
- A script that does run inside the workbench. It acts with the session of the page. The
  content security policy limits where a script can come from, not what it can do.
- Another user of the machine who takes Spork's port while Spork is stopped, when the
  owner's browser then loads the workbench address. The page of that user cannot take the
  session out of the browser: a credential works for one run of Spork, and the key cannot
  be read. A page of that user that is still in the browser when Spork is back can act
  with the session. To end it, sign out of the workbench, close its tabs, and clear the
  site data of the address. If the sign-out is not possible, stop Spork and delete
  `run\sessions.json`: every browser then signs in once more.
- A page that looks like the workbench at another address, such as `localhost` with
  Spork's port over IPv6. It holds no session and gets none. The address of the
  workbench is `127.0.0.1`.
- A device that accepts the browser warning without comparing the fingerprint. Anybody on the network path can
  then show their own certificate and read the password and the session.
- Anybody who copies the run folder can show a certificate that a device which trusts the authority accepts, for a
  private IPv4 address. The name constraints keep the authority away from the names of the internet.
  The firewall of the machine must allow the control port for another device to reach it; Spork changes no firewall
  rule.
- Anybody on the network who spends the 5 tries of a minute, so that the owner cannot sign in with the
  password in that minute. `spork open` on the machine still signs in.
- A caller counts as on this machine when its connection comes from a loopback address or from an address of
  this machine. A proxy or a tunnel that runs on this machine in front of the workbench makes every caller
  behind it such a caller. Do not put one in front of the workbench.

### 7.3 Secrets

The Hugging Face token, gateway keys, the admin token and engine keys never appear in
arguments, logs, error messages, API responses or the UI after creation.

A file that holds a secret is private from the moment it exists. `store.WriteSecretFile` and
`store.WriteSecretJSON` take no mode and make the file owner only. Every secret file and every
conversation is written with them. A guard test reads the product code. It fails in these cases:

- A raw `os` write outside `store` that is not on its allow list, or that differs from the call on the list.
- A listed secret file that is written another way.
- Any other write through `store` that has no entry with a reason, also when a struct field holds the write function.
- A new field in the data of a plain file, or a new caller of a plain writer that takes any bytes.
- An exported function of `store` that no list classifies.

A field type that the guard cannot resolve fails the test. The guard reads the source and not the values. It does not see:

- a secret that is put into a field that is already listed
- a value inside a field of an open type, such as `any`
- what a type writes through its own JSON encoder
- a function that encodes another type than the one its entry names, when the text of the call stays the same
- a file that is renamed or linked onto a secret file

A write to the settings file of another program goes through an owner-only temporary file. The next Apply or Undo for that file removes a temporary file that a crash left. The file keeps its access rights, except while it holds a gateway key: then it is owner only, and Undo puts the old rights back when that is safe. On Linux the rights are the mode and the group. When Spork cannot keep the group, and the group makes a difference, the file stays owner only and the answer says so. The same holds for a file with a Linux access list. Spork sets the rights only on the file that it wrote: a link, or a file with other content, in its place is not changed. Undo gives a right only when the file had it before the setup and still has it. A file that is owner only as Spork left it gets the first rights back. When Spork cannot compare the two, the file stays owner only. Undo gives owner-only rights to a file whose restored content has a value in the key field of the tool, or a gateway key anywhere, whatever the record says. A value that the person had in that field before the setup also keeps the file owner only at Undo. When Spork cannot read the rights, the answer says that Spork cannot say who can open the file. The integrations journal holds the record of the rights, so it is a secret file.

Before Spork creates a gateway key for a settings file, it proves that a file in that folder can be owner only. It writes the copy of the settings file, or an empty one when there is none, and reads the access rights back. Without the proof, Apply is refused with `integration_cannot_apply` and creates no key. On Windows, Spork also reads whether the volume keeps access lists. When it keeps none, the integration shows as set up by hand. Linux and macOS have no such flag, so the preview says that the check comes at Apply. On Linux and macOS the proof is the mode of the file and its owner. After a write, Spork says that only your account can open a file only when it has read that back. Before the write, the preview says it for a volume that keeps access lists, and Apply proves it before the key exists. The proof is what the system reports: Spork does not see a server that reports rights and does not enforce them.

### 7.4 Network traffic

| Traffic | When | Can be turned off |
|---|---|---|
| Engine release feeds: `api.github.com`, or the host of the repository that the owner sets for an engine | 2 minutes after the daemon starts and then daily; and when the user asks on the Engines tab | Yes: `updates.check` turns off the daily check |
| Hugging Face API: search, repos, model cards | When the user searches or opens a repo | Not used unless the user acts |
| Hugging Face downloads, and the file-storage hosts that the Hub redirects a download to | When the user downloads. A download that was running or queued resumes when the daemon starts | Pause or cancel the download |
| Engine archives from the release pages of the repository of the engine on `github.com`, or the host of the repository that the owner sets | When the user installs or updates an engine | Not used unless the user acts |
| The pinned `uv` from `github.com/astral-sh`, and the Python and packages that `uv sync` fetches for the lock file of a Basalt release | During a Basalt install | Not used unless the user acts |
| NVIDIA CUDA redistributables (`developer.download.nvidia.com`): the cuBLAS archive of Basalt | During an install of Basalt that the user starts, only when no known copy has the libraries | Not used unless the user acts |
| Spork release feed: `api.github.com`, the releases of `bambash/spork` | 2 minutes after the daemon starts and then daily, in a release build only | Yes: `updates.check` turns off the daily check |
| Catalog refresh | Planned, not built (issue 63) | |

Every request of Spork sends the user agent `spork/<version>` and nothing about the machine or the
user. The Hugging Face token goes only to the host of the Hub, never after a redirect to another
host. Nothing else: no analytics, no crash reports, no identifiers.

### 7.5 Kept conversations

The daemon keeps each conversation that a client saves through `/api/v1/chats`, in
`history\chats\`, one file for each. A file holds the title, the instructions and the other
settings, the prompts, the replies, the thinking, and the model name. A file without the settings
loads with none. Only the owner account, SYSTEM, and the Administrators group can
read a file. Spork sends a conversation only to a holder of the admin token or a workbench
session. It never writes the text to a log or to an event, and it never deletes a conversation
by itself. Software that runs as the same user can read the files.

## 8. Workbench

The workbench is a single-page app served by the daemon. It works offline: no CDN, fonts
and scripts are in the binary. It is the same in the native window and in a browser.

| Area | Purpose |
|---|---|
| Home | The loaded model, the numbers of today, usage by day and by model, the gateway address, the inspection grade; the machine vitals and the memory plate one step away |
| Models | The library: families, variants, details, load and unload, launch settings, effective command line, engine log, idle unload rules |
| Models: tab Discover | The catalog with the memory fit of each model, Hugging Face search, downloads |
| Models: tab Engines | Installs, versions, updates, rollback |
| Usage | The totals of a span, the request log, and the clear of both. Outside the rail: Home links to it |
| Chat | Talk to a loaded model, with reasoning and images. A list opens the kept conversations |
| Bench | Benchmarks, history, comparisons |
| Doctor | The health inspection |
| Settings | Folders, network, updates, power policy, appearance |
| About | The licence of Spork, the statement on names, the engines with their sources and licences, and the third-party components with their licence texts |
| Setup | The first-run steps, one action for each. The daemon keeps only the choices of the person (`GET` and `PUT /api/v1/setup`). |

Design rules are in brand.md. The short form: labels on controls are literal; personality
lives in headings, empty states and status lines; a plain-speech switch removes it.

**Notifications.** A fact that the owner should act on, such as a load that failed or a
download that ended, becomes a notification. A new one shows as a popup on the page that is
open, and stays in the list of the notification button until it is dismissed. The daemon
sends a kind and parameters, never words: the workbench writes the title, the text and the
button of each kind from its string table, so every word follows brand.md and no text of
the server becomes markup. A notification has a key that names its fact. The same fact
raises one notification, and a dismissed key keeps it away for 30 days. A source withdraws
a notification whose fact is no longer true. A parameter is a name of at most 200 bytes,
never a path, a secret or a prompt. Spork shows no notification of the operating system and
plays no sound.

**Conversations.** The Chat page keeps a conversation through `/api/v1/chats` (section 7.5). It makes the conversation when the first message is sent and saves it when a reply ends, in any way. The address holds the ID, and never a title or a text. The title is the first message, cut to 60 characters, until the person renames the conversation. A rename keeps the messages. The page sends one write at a time with the revision that it read. After a stale one it saves nothing until the person loads the conversation again. A refused save shows a notice, and the messages stay on the page. The browser stores no part of a conversation. With `chat.keep_history` off the page has no list and sends no write. The page shows no title. A screen reader still gets one. The button in the message box names the model that gets the next message. While the engine reads a long prompt, the place of the reply shows how much of it is read. The number is the engine's own. The page asks for it only when the instance says that its engine takes the field (`reports_prompt_progress`), and an engine that reports nothing leaves the plain waiting line. A screen reader hears the percentage every 5 seconds. A conversation can have instructions, a temperature and a longest reply. The page sends the instructions as the first message with the role `system`, and leaves out each value that is not set. A save without `settings` keeps the stored ones.

**A model that loads.** A message sent while a model loads waits in the message box, and the place of the reply shows the state of that load. The page sends the message once, when the instance is ready. **Stop** ends the wait, and no message is sent. It cancels a load only when this page started the load and the load waits behind the running model (section 6.2). The **Models** page cancels any other load. A load that has started goes on in the daemon. The line above the box says so, and says where to stop it. When the page is left, a new conversation starts, or the conversation is loaded again, the wait ends, the load goes on, and the message is not sent. A wait that ends unsent keeps its text: a plain message stays in the box, and the text of a waiting edit moves into the draft.

**A model that is not loaded.** The list of the Chat page holds every model that an engine can load. It reads the models, the fit, the engines, the downloads and the conversions only while the list is open. While nothing is loaded, the page also reads the models and the fit, the engines, the downloads and the conversions that the default of a send needs. A model that the list shows as off is never the default. While one of those reads is out or has failed, there is no default. A message to a model that is not loaded starts its load through the start route of the fleet, with `replace` when another model is loaded, and with no launch settings, so the saved ones apply. A choice starts no load: only a send does. The page does not use load on demand, because that setting is for clients of the gateway. The line above the box says what a send does, and which loaded model it unloads first. A model that does not fit, or whose engine is not ready, cannot be chosen. A pinned model asks before it is unloaded. A conversation that is opened again does not start a load without a choice.

**Device report.** `POST /api/v1/bench/report` writes a device report in Markdown: the laptop, the
GPU, the memory and the share of the GPU, the driver, Windows, Spork, the engines that work, the
finished benchmarks that the owner picks (at most 10), and the Doctor findings that are not OK.
The Bench page shows it with a copy button and a link to the device report form on GitHub, and
`spork report` prints it. Spork never sends it. The link fills the fields of the form through the
query of its address while the address stays under 6,000 bytes, and else only the short fields.
Opening the link makes the browser send that query to GitHub, so the report text goes to GitHub
when the owner opens the link, before any submit.
The report copies facts from an allow-list only. It copies no ID, path, served name, firmware
version, Doctor summary or evidence. It withholds a whole value that looks like a path or holds
the user name, the full name, the host name or the name of the home folder. The load time comes
from the fleet while the fleet still lists the instance of a result.

## 9. Build, test and release

- Go 1.26, `CGO_ENABLED=0` for release builds, target `windows/arm64`. A source build can also
  target `linux/amd64` for Basalt. All packages also compile on Linux so CI can test them.
  Windows-only code lives in `_windows.go` files with stubs.
- The workbench builds with Vite into `internal/webui/dist`, which the Go build embeds.
  A placeholder is committed so the Go build works without Node.
- CI is GitHub Actions. The `PR` workflow runs on every pull request to `main` that is
  not a draft: web typecheck, lint, test and build; Go vet, lint and race tests on Linux,
  a cross-vet for `windows/arm64`; Go build and tests on a hosted Windows on Arm64 runner;
  the site; the lint of the workflows and the dependency audits. A pull request merges
  when the `Required checks` job of `PR` and the `Private terms` scan pass.
- Varroa can also build a commit from the `Jenkinsfile`. It runs the same checks through
  `tools/ci.sh` and builds `spork.exe`. Its result does not gate a merge.
- Windows-only behaviour is tested on a real RTX Spark with `tools/preflight.ps1` before
  a pull request that changes it is merged.
- Tests never touch a real engine, the real home directory, or a real power setting.
  The fake engine and temporary directories stand in.
- release-please cuts each release from the Conventional Commits on `main`. The `Release`
  workflow builds the archive, `SHA256SUMS`, the software bill of materials and the
  winget manifest, and attests their build provenance. The signed manifest that the
  self-update reads (`release.json` and its signature) comes with the self-update.
  [releasing.md](releasing.md) has the steps.

## 10. Decision log

Add a row for every decision that a future contributor could reasonably question. Do not
edit old rows; supersede them.

| ID | Date | Decision | Why |
|---|---|---|---|
| D1 | 2026-12-18 | Go, one module, two executables (`spork.exe`, `spork-app.exe`). | A native Arm64 binary with no runtime to install. The CLI needs a console program and the tray needs a GUI program; Windows does not let one executable be both well. |
| D2 | 2026-12-18 | The UI is a web app (React, TypeScript, Vite) embedded in the daemon. | One UI for the native window, the browser and remote viewing. No CDN, so it works offline. |
| D3 | 2026-12-18 | Two listeners: control on 7776 (loopback only), gateway on 7775. | Exposing the API to the LAN must never expose the admin surface. 7775 spells SPRK on a phone keypad. |
| D4 | 2026-12-18 | No Windows service and no administrator rights. | Engines need the user's session, folders and tokens. A per-user process is simpler to install, update and remove. |
| D5 | 2026-12-18 | One model per engine process; engines listen on loopback. | One unit for admission, logs, metrics and stop. The proven shape from the reference design. |
| D6 | 2026-12-18 | Engines outlive the daemon; re-attach by process ID and creation time. | A Spork update or crash must not unload a 60 GB model. |
| D7 | 2026-12-18 | Files, not a database: TOML config, JSON state, JSON-lines history. | Small data, simple backup, nothing to migrate, smaller binary. Revisit if queries need it. |
| D8 | 2026-12-18 | Model knowledge is a versioned catalog with provenance. | The reference design kept it in name matches and comments; it could not be updated or tested apart from the code. |
| D9 | 2026-12-18 | The fit model covers Windows RAM, locked RAM and commit, not only GPU memory. | Most recorded load failures on the reference machine were RAM failures. |
| D10 | 2026-12-18 | The admin API needs a token or a workbench session, even on loopback. D30 says how the workbench holds its session. | Loopback is open to every user and every browser tab on the machine. |
| D11 | 2026-12-18 | No telemetry. Update checks are visible and optional. | A public tool for people who chose local inference. |
| D12 | 2026-12-18 | Every download is verified before use: signature where the publisher signs, SHA-256 otherwise. | Spork runs what it downloads. |
| D13 | 2026-12-18 | A fake engine and a demo mode are part of the product. | Tests and UI work must not need a GPU or disturb a loaded model. |
| D14 | 2026-12-18 | Literal labels on controls; personality in copy; a plain-speech switch. | Friendly and distinct without costing clarity. |
| D15 | 2026-12-18 | The Go module path is `spork` until the public home is chosen. | A forge host name in the module path would ship inside every binary. |
| D16 | 2026-12-20 | Spork is under the MIT licence, with the copyright line "Copyright (c) 2026 The Spork Authors". NOTICE lists the third-party components of the program and the workbench, and CI fails on a licence that `tools/allowed-licences.txt` does not list. | The owner chose MIT. The components are under permissive licences that fit it. No personal name ships in the product. |
| D17 | 2026-12-18 | CI runs on Linux; Windows-only code is cross-vetted in CI and tested on hardware before merge. | The CI system has no Windows Arm64 agent. |
| D18 | 2026-12-18 | The Hugging Face client is native Go. | No Python needed for Spork itself; real range-request resume. |
| D19 | 2026-12-18 | Engines that need Python get it from a Spork-managed `uv`. | The system Python is not Spork's to change, and may be missing or x64. |
| D20 | 2026-12-18 | Loads run one at a time, and wait in a queue. | Two loads at once overcommit memory. A queue is kinder than a refusal. |
| D21 | 2026-12-18 | The sleep guard is held while a model is loaded, not only while it generates. | The crash happens with a model resident, idle or not. |
| D22 | 2026-12-18 | Doctor fixes are opt-in, explained, journaled and reversible. | Spork is a guest on the machine. |
| D23 | 2026-12-18 | Launch settings are called recipes; conversion is called prep. | One word per idea, in the product and in the code. |
| D24 | 2026-12-18 | Start with one engine process per Basalt model, not Basalt's own multi-model server. | Uniform lifecycle across engines, and it is the arrangement verified on the reference machine. Revisit when live testing shows the swap cost. |
| D25 | 2026-12-19 | A process is known by its ID and its creation time together. The creation time is saved as text. | Windows reuses process IDs, so an ID alone can name a stranger. A creation time is larger than 2^53, so a reader that holds JSON numbers as floating point would change it. |
| D26 | 2026-12-19 | Spork asks an engine to stop with a console break event to the process group of its first process, sent by a hidden helper command (`spork proc-signal`), and ends the process tree after the grace time. | Windows has no signal for another process. The helper attaches to the engine's own hidden console, so the daemon keeps its console, and no window message or remote thread is needed. |
| D27 | 2026-12-19 | The stop rule and the readiness timeout are data in the launch plan. Adapters are held in a registry that the daemon builds. | The fleet can save a plan's stop rule and use it after a restart. An adapter stays a set of pure answers that a contract test can check. Supersedes the `Stop` method of the first draft. |
| D28 | 2026-12-19 | The config file holds only the settings that differ from the defaults. Spork writes the file itself and does not keep comments. | A new default reaches every user who did not choose otherwise. A file that Spork can always write back exactly is worth more than hand comments in it. |
| D29 | 2026-12-19 | The gateway checks the `Host` and `Origin` headers and takes JSON bodies only, even when no API key is set. | A page in the user's browser can reach a loopback port. Without these checks it could run the loaded model. |
| D30 | 2026-12-19 | The workbench session is a bearer token that the browser keeps in the storage of the workbench's origin. There is no session cookie. The daemon keeps the list of sessions. | A cookie has no port in its scope: every other server on the loopback address receives it, and a program can replay it. Browser storage is scoped to the port. A browser never sends a bearer token on its own, so a request forged by another site carries no credentials. Supersedes the session cookie of the first draft. |
| D31 | 2026-12-19 | The daemon proves that it knows a token before a caller sends that token: the admin token to the Go client on every new connection, the session to the workbench. The run file's process identity is not used for this. | After a crash the run file can name a port that another program has taken. A live process with the right ID and creation time does not prove who holds the port, and the look at the process and the connection are two steps. Only a proof over the token ties the answer to the daemon. |
| D32 | 2026-12-19 | The control listener and the gateway bind with exclusive use of the address and port. A bind that finds the address in use tries again for up to 1 second. | With exclusive use, a second bind of the same address and port is always refused. Without it, the answer depends on the Windows version, the accounts and the socket options. Microsoft documents that such an address can stay taken for a time after its listener closed. The reference machine freed it at once in every case that was measured, so the retry is a short guard for the documented case and not a need that was seen. |
| D33 | 2026-12-19 | `store` may import `winsys`, and nothing else from Spork. A write with a mode that admits the owner only creates its file with an owner-only access list on Windows. | Windows ignores file modes, and a file that is made private after it was created can be opened in between. A file in a folder whose access list admits the owner only is private from the moment it exists, but that depends on the folder: the user can choose the home folder, and another tool can change the access list of a folder later. An access list that is part of the creation call does not depend on the folder. That call is a Win32 call, and `store` is where secret files are written. |
| D34 | 2026-12-19 | An option of an engine build is closed until its adapter has sorted it. The adapter reads the options of a build and offers only the ones that its own table names as open. | An engine gains options with every release, and a new option can open a listener, load a script or read a file. A list of refused options cannot name an option that does not exist yet. An allow-list fails closed. |
| D35 | 2026-12-19 | Until the fleet can attach to an engine again, the daemon stops its engines when it stops. D6 stays the goal. | An engine that outlives a daemon which cannot find it again holds memory that no part of Spork can show or free. The next daemon would have to stop it anyway. |
| D36 | 2026-12-19 | The gateway may bind an address that other machines reach with `gateway.lan` true and no API key, until keys exist. The workbench sets `gateway.lan` from the address that the user chooses. | The owner wants other machines to reach the served model now, and keys are a feature of their own. The Settings page says in plain words that every machine on the network can then use the loaded model, and that Windows may ask whether Spork may use the network. |
| D37 | 2026-12-19 | Replaces D36. The gateway binds an address that other machines reach only while at least one API key exists. A save of such an address without a key is refused; a start with one falls back to `127.0.0.1` and reports it; the last key cannot be revoked while the address is such an address. | Keys exist now, so the open LAN of D36 is no longer needed. A start must not fail for a setting that the user can fix in the workbench, so it falls back to loopback rather than to no gateway. |
| D38 | 2026-12-19 | The idle time and the pinned models are the policy of the fleet. The fleet state file keeps them, and the workbench changes them with PUT /api/v1/fleet/policy, not in the config file. | The fleet applies a change at once while it runs; the daemon reads the config file at start only. Pins are state about models, and the idle time belongs beside them. |
| D39 | 2026-12-19 | Replaces D35. A daemon that stops leaves a ready engine running, and the next daemon takes it over (section 6.2). An engine that is still loading is stopped. `spork stop --engines` unloads every model first. The fleet keeps the engine key in a file of its own in the instance folder, for the owner only. | A rebuild or an update of Spork must not cost a model load (D6). An adapter can give the key to its engine by the environment alone, so the next daemon needs a copy that it can read. A key file is already how two engines get their key, and the folder and the file admit the owner only. |
| D40 | 2026-12-19 | Replaces the loopback-only rule of D3 for the control listener. The control listener may bind every IPv4 address with `control.host` = `0.0.0.0`, `control.lan` true and a workbench password; a start without a password falls back to `127.0.0.1` and reports it. A device on the network signs in with the password. A session made on the network cannot change the workbench address or the password, and setting or clearing the password ends every such session. There is no TLS. | The owner wants the workbench on other devices without a command on the machine. A password is the least that keeps the admin surface from every device on the network, and a slow salted hash makes a copied file slow to crack. A session made on the network is limited so that a password read off the network cannot lock the owner out. TLS needs a certificate that a browser trusts on a local address, which is a feature of its own. |
| D41 | 2026-12-19 | A start with no settings uses the saved settings of the model. On an engine whose cache grows with the conversation, a start whose settings hold no context length gets the full context of the model. A start with settings uses those alone. | A model that states a context of a million tokens started with the engine default of 8,192 tokens and refused a prompt of 40,000. On such an engine the full context costs no memory at the start, so the default takes nothing from the owner. An engine that may hold memory for the whole context keeps its own default until the owner decides. |
| D42 | 2026-12-19 | A load on demand that fails before its model is ready brings back the model that its swap unloaded, once. The fleet remembers the failed load in memory for 15 minutes, keyed by the model files, the engine copy and the launch settings; while the record holds, the gateway answers a request for that model at once and starts and stops nothing. A load from the workbench always tries. | A client that sends the same request again unloaded the working model and started the engine at each try, and left nothing loaded. The record lives in memory only, so a restart of the daemon, a change of the files, the engine or the settings, or a load by the owner gives the model a new try. |
| D43 | 2026-12-19 | The daemon keeps the notifications of the workbench and sends each as a kind with parameters. The workbench writes the words. A key per fact stops duplicates, and a dismissed key is remembered for 30 days. | The words follow the string table and plain speech, and no text of the server is shown as markup. A check that runs every day must not raise the same fact every day. |
| D44 | 2026-12-19 | The gateway loads a model on demand only when its engine is in `gateway.on_demand_engines`, Basalt alone by default. A request for a model of another engine that is not loaded gets `model_not_on_demand` at once and changes nothing; the owner loads that model from the workbench. Which model a load on demand unloads does not change. | Basalt is the fastest engine on the machine and its loads take seconds. A load of another engine can take minutes, or fail for reasons that Spork cannot see before the start, and a client that names such a model by mistake must not unload the model that works. |
| D45 | 2026-12-19 | The default port of the control listener is 8765. It replaces the 7776 of D3; the gateway default stays 7775. | The owner chose 8765 as the management port of Spork. A config file that sets control.port keeps its value. |
| D46 | 2026-12-19 | Spork installs Basalt into `engines\basalt\<version>`, adds the folder to `engines.dirs` and records the copy as managed. The Python environment is made after the copy is in that folder. The default can change while a model runs: it applies at the next start. `enginemgr` imports the Basalt adapter for its channel. | `engines.dirs` is already the one list that a start reads, so a managed copy needs no second path. A virtual environment holds absolute paths and does not survive a move. An update must not stop a running model, and the owner wants one click to update. The checks of a release are the adapter's knowledge, and `enginemgr` sits above the adapters in section 2.2. Supersedes the rule of 4.3 that the switch waits until no model runs. |
| D47 | 2026-12-19 | The model list of the gateway states the context that a request gets (the loaded instance, else the saved context setting, else the model files) under `context_length` and `context_window`, the longest reply under `max_output_tokens` and `max_completion_tokens`, the input modalities under `architecture`, and the owner's reasoning facts. The owner sets the longest reply, images, reasoning and the reasoning levels of each model in Spork; the facts change no start. | A harness sizes its prompts and its replies from the model list, so the list must state what the engine holds, not what the model file says. A proxy in front of Spork passes on only what the list states in the keys that it knows, and one known proxy reads `context_window` and nothing else. The longest reply by default leaves three quarters of the context for the prompt, so an engine does not refuse a request for the sum of the two. |
| D48 | 2026-12-19 | Adds to D46; it replaces nothing that D46 did not already replace. The workbench starts an install that also makes the new copy the default with one click on "Update <engine> to <version>", and the click is the confirmation. A check once a day, while `updates.check` is true (on by default), raises that notice. The check asks an engine's feed at most once a day: a saved answer younger than a day serves it, and a switch turned on runs the check at once, still under that floor. | The owner wants one click from the notice to the new version. A running model is not stopped by an update (D46), so making the new copy the default costs nothing until the next load. The once-a-day floor keeps a daemon that starts often from asking the publisher often. |
| D49 | 2026-12-19 | A stop of the daemon lets the gateway replies in flight end first, two minutes by default, and takes no new request meanwhile; then it cuts the rest, and a cut stream ends with an error event with the code `gateway_stopping` in the shape of its API. The daemon does the wait, so every caller of the stop route gets it. A signal waits for nothing. | A restart cut streamed replies with no completion marker, and a client could not tell a stop from a network fault. A wait in the daemon keeps the rule in one place, and a stop by the system must not hang for minutes. |
| D50 | 2026-12-20 | Each engine follows one repository that the owner sets in `engines.repos.<engine>`: GitHub, or a forge with the release API of Gitea and Forgejo, over HTTPS only. Spork reads the setting at each call. A release is verified only by a key that Spork pins. Spork installs an unverified release only from a repository that the owner accepted from this machine; the acceptance names the repository, so a change asks again. A release without a checksum is never installed. `newer` and the update notice compare only copies of one repository; a copy that Spork did not install compares with the default repository as before. Spork installs releases only and builds nothing from source. | The owner runs forks and custom builds. A checksum from a release list proves a complete download, not the publisher, so the owner takes that risk once per repository, and a session from the network must not point the installer at other code. The version numbers of two repositories do not order. A build from source needs tools that the machine may lack. |
| D51 | 2026-12-20 | Doctor does not check or change power settings: it has no power checks and offers no power fix. An entry of a power fix in the undo journal can still be undone. | The checks cannot know a setup that the owner tuned by hand, and the right values differ by model and by owner. A write of a power plan makes that plan active again, so Windows applies every stored value of it. The vendor tool of the reference machine changes the active plan with the power mode and the charger, so a fix holds for one plan only. |
| D52 | 2026-12-20 | The work moved to the public GitHub repository `bambash/spork`: issues, pull requests, CI and releases. GitHub Actions gates a merge with the `Required checks` job of the `PR` workflow and the `Private terms` scan. Varroa builds from the `Jenkinsfile` and gates no merge. release-please cuts the releases, and the rolling pre-release of every merge ends. Adds to D17: Go also builds and tests on a hosted Windows on Arm64 runner; the tests that need an RTX Spark still run with `tools/preflight.ps1` before a merge. | A contributor must see the checks that judge a change and read their logs. Varroa never builds a pull request from a fork, and its logs are not public. A tagged release with checksums and an attestation replaces a pre-release that changed with every merge. |
| D53 | 2026-12-20 | Replaces D15. The Go module path is `github.com/bambash/spork`. | The public home is chosen (D52). The path names the public repository, so the imports and `go install` work for everyone. |
| D54 | 2026-12-20 | Demo mode runs in the foreground only (`spork serve --demo`), in a new temporary home folder that it removes when it stops, on ports that the system chooses unless a flag names them. A demo daemon restores no fleet state and stops its own engines when it stops. `spork start` and `spork restart` have no `--demo`. A client command reaches a demo daemon only with `SPORK_HOME` set to its home folder. | A demo must be safe beside a real daemon: it may not read or change the real home folder, end a real engine, or take the default ports. |
| D55 | 2026-12-20 | When no known copy has the cuBLAS libraries of Basalt, the install downloads them from NVIDIA's CUDA redistributables: one `libcublas` archive per platform, pinned by its address, size and SHA-256 from NVIDIA's manifest, for the CUDA release that the Basalt archive names. Only the two libraries and NVIDIA's licence file leave the archive, each checked by its own size and SHA-256. A known copy stays the first choice. Only Windows on Arm is pinned. The Engines page says, before an install starts, that the install can download NVIDIA software under NVIDIA's licence, and links it; there is no checkbox. | Spork must install Basalt on a laptop with nothing on it (FN-32). NVIDIA publishes the archive with a SHA-256, and Basalt's own install notes name this source. The laptop downloads the files from NVIDIA, so Spork does not redistribute them. The owner learns of NVIDIA's terms before the download, without a step that stops a one-click install. |
| D56 | 2026-12-20 | Spork proposes launch settings from rules in package `recipe`. A rule sets one setting of one engine, names its field note and says whether it was measured on the reference machine. It proposes only on an RTX Spark, only a value that the build takes, and never the context length. Two rules may set one setting in disjoint bands. A start that names no settings, for a model with no saved settings, sends the proposed values unless the owner ignored them. A proposal never fills a gap in the settings of a request or in the saved settings. The full-context rule of D41 stays as it is and applies after the proposal. The choice to ignore is kept with the saved settings of the model. The first rules cap the experts that Basalt keeps in RAM at the two splits where the cap was measured (FN-46), and every other split gets no proposal. | A new owner should load a model with settings that suit the laptop without reading the documentation of the engine. A value is proposed only where it was measured: the cap that loads depends on the RAM that Windows sees, and two splits give two values, not a formula. A merge key by key would put values into a start that the owner did not choose, beside the ones the owner chose, so the owner's settings stay whole, as the saved settings already do. The choice to ignore must outlast the form, or the next load would bring the proposal back. The full context applies on every machine, also one that is not an RTX Spark, so it is not a rule of the proposal. |
| D57 | 2026-12-20 | The device report is Markdown that the daemon writes from an allow-list of facts, for the workbench and `spork report` alike. Spork never sends it: the owner copies it, or opens the GitHub form with the fields in the query of its address, which the browser then sends to GitHub. A value that looks like a path or holds the user name, the host name or the name of the home folder is withheld whole. | One writer keeps the workbench and the command line the same, and one test proves what the report holds. An allow-list does not pass a field that is added later. A value withheld whole leaves no part of a name. Spork sends nothing about the machine (D11), so the owner reads the text before it leaves the laptop. |
| D58 | 2026-12-20 | Replaces the CI sentence of D16. The licence check also fails on a licence file whose text matches no template in `tools/notices.py` and no digest in `tools/allowed-licences.txt`, on a `no-text` or `exact-text` line that no component uses, and on a `NOTICE` file of a component that is not under Apache-2.0. | A licence text that no rule matches is a licence that nobody has reviewed. An unused exception is a stale one. A `NOTICE` file adds terms only under Apache-2.0, so another licence with one needs review. |
| D59 | 2026-12-20 | The daily check also reads the release list of `bambash/spork` and raises `spork_update` for a newer release. It uses the cache, the schedule and the switch `updates.check` of the engine check, and asks nothing in a build without a release version. The meta answer and `spork status` carry the newer release. Spork does not install itself. | The owner asked for it. One switch keeps D11 simple. A build from source has no release to compare with. A self-update replaces a running program and is out of scope. |
| D60 | 2026-12-20 | A session of the network manages Spork, not the machine: it may manage models, downloads, launch settings, benchmarks, usage, the update check, the model folders and stop. Only the admin token and a session of this machine may change what Spork runs (engine folders, engine installs and removals, engine repositories), who can connect (gateway keys, the gateway address, the workbench address and the password), or other programs (the setup of a coding agent, and Doctor fixes). | The sign-in is one password over plain HTTP, so a session from the network must not decide what Spork runs, who can connect, or what another program reads. |
| D61 | 2026-12-20 | Replaces the sentence "There is no TLS" of D40, and the rule of D60 for a session of the network. In network mode the control listener serves HTTPS and plain HTTP on one port, chosen per connection; it answers plain HTTP only to this machine, sends a page load of another machine to HTTPS, and refuses every other plain request of another machine with `https_required`. Spork makes a certificate authority of its own in the run folder, limited by name constraints to private IPv4 addresses and to no host name, and issues the workbench certificate from it for the private IPv4 addresses of the machine and `127.0.0.1`, again on a connection to a new address and 30 days before its end. A session made over HTTPS has every right of a session of this machine. A network session made over plain HTTP before this change ends. Spork installs no certificate and changes no setting of the system. | The owner wants the full workbench on other devices. One port keeps the address, the firewall rule, the run file and the command line. A device that trusts the authority once stays trusted when the address changes. The name constraints keep a copied key from vouching for any site of the internet. |
| D62 | 2026-12-20 | Every writer of the config file takes one lock across processes: the lock file `config.toml.lock` beside the file. It exists only while a writer holds the lock. A writer that finds the lock held waits up to 5 seconds, then gets `file_busy` and the file stays as it was. A change of the file runs in `config.Update`, which reads and writes under the lock. | Two writers that each read the file lose one of the two changes. A lock in one process does not stop the CLI or a second daemon. |
| D63 | 2026-12-20 | While a prep job is reserved or runs, the fleet starts no engine. An explicit start gets 409 `prep_job_running` with the job as `job`, and a load on demand gets 503 `model_load_failed` with the class `prep_running`; both are refused before anything is stopped. A swap that is under way when the job starts can still end with its old model stopped, and a start that prep refuses still holds the job slot for its checks. | A conversion can run for an hour, so a queued load would hold a chat client that long, and a refusal names the job so that the owner can wait or cancel it. D20 queues two loads; this row refuses a load that comes during a conversion. |
| D64 | 2026-12-21 | A launch setting has one of three kinds. A JSON object (`speculative-config`, `hf-overrides`, `kernel-config`, `compilation-config`, `default-chat-template-kwargs`, `engram-config`) has its allowed keys, or a key pattern with denied keys, and bounds on its size, depth and key count. A path (`hf-config-path`, and the `model` key of `speculative-config`) is the folder of a model that the library lists. A plain value (`load-format`, `block-size`, `distributed-executor-backend`, `tensor-parallel-size`) is a choice or a number within bounds. Spork writes each object again in canonical JSON into the config file of the start; the text that the user typed never reaches the engine. `load-format` and `distributed-executor-backend` take only values that read no network, load no pickle and join no cluster; `tensor-parallel-size` takes only 1. | A working start needs these settings, and each object can load code, read a file or reach the network through one inner key. An allow-list inside the value keeps D34 true one level down. |
| D65 | 2026-12-21 | Spork installs the Windows on Arm64 port of vLLM from a release of the repository that `engines.repos.vllm` names. The archive and the wheel are checked against the SHA-256 digests that the release API gives for each asset, and a release without them is not installed. The wheel inside the archive must have the digest of its wheel asset. The requirement files of the archive may hold only pinned names and the NVIDIA flash-attn wheel by its hash, and Spork checks them before any `uv` command runs. Spork passes the two indexes itself (NVIDIA's for the vendor packages, PyPI for the rest), installs binary wheels only, and never runs a script from the archive. The packages of the environment are pinned by version, not by hash: `uv` checks the hash that each index gives. | The port signs nothing and ships no checksum file (FN-66). A digest from the release API proves that the download is the one that the repository published. An index, a build script or a requirement line from the archive would let the archive choose what runs. |
| D66 | 2026-12-21 | The check of an engine that uses the GPU is skipped while an instance runs, loads or is queued, and the record of the copy says `not_run`. The install ends well without the check. The vLLM channel is the first that needs an idle GPU. | The check of the port imports the engine and can touch the GPU. The adapter of the port says that the check must not run beside a served model without the owner's consent. |
| D67 | 2026-12-21 | The workbench shows the default view first. A page or a row has one primary action. Launch settings, engine sources, folders, storage, conversion, network settings and passing Doctor findings sit in closed disclosures, one step from where a person looks for them. A disclosure that holds a problem opens and counts it on its button. Home shows the first steps from the state that the daemon already reports, with no setup state of its own. | A person who has never run a local model must get one running without meeting a setting they do not understand, and an expert keeps every control. |
| D68 | 2026-12-21 | An engine whose install is large or runs third-party code is advanced, and its channel says so with `needs_confirm`. The API refuses an install of such an engine with 409 `engine_install_unconfirmed` unless the request carries `confirm: true`. The refusal comes before the feed is read and before any job starts. The releases answer carries the facts of the install: the download, the disk space, the time, the hosts and whether the packages are pinned by version only. A one-click update (D48) sends no confirmation, so for such an engine it ends in this refusal. | 5 GB and code from several hosts deserve one look before they arrive. A request that carries no confirmation must not install such an engine, so the check sits in the API's installer and not in the page. |
| D69 | 2026-12-21 | llama.cpp has two install sources, `upstream` (`ggml-org/llama.cpp`) and `unsloth` (`unslothai/llama.cpp`). The repository that the engine follows chooses the source: the owner `unslothai` means Unsloth, and any other repository means upstream. The default repository stays `ggml-org/llama.cpp`. | The repository setting and its guard already exist, and two settings could disagree. |
| D70 | 2026-12-21 | An upstream llama.cpp release has no checksum file and no signature. Spork takes the SHA-256 digest that the GitHub release API states for each asset, and names it as a GitHub checksum. A release without that digest is `checksum_missing`. Both sources are unverified and need the acceptance of the repository. | A checksum from the forge proves that the download is complete. It does not prove who built the file, and the page says so. |
| D71 | 2026-12-21 | A version folder can be named by a build tag: `b<digits>` for upstream, and `b<digits>-mix-<commit>` for Unsloth. For upstream, Spork ignores the pre-release mark of a build release, because the project marks every build. | Otherwise no upstream build is ever the latest release or an update. |
| D72 | 2026-12-21 | An install can carry extra archives of the same release. Each is checked by size and SHA-256 and unpacked beside the program. An engine can require files beside the program after the unpack; a miss is `runtime_library_missing`. | Upstream ships the CUDA runtime as a second archive (FN-50). |
| D73 | 2026-12-21 | The advice texts for a failed load live in Go, in `internal/advisor`. The workbench shows the words that the daemon sends and holds only the labels around them. | One set of texts serves the page, the CLI and the API. A rule is tested beside the log excerpt that it matches. The advice holds no log text. |
| D74 | 2026-12-21 | A converter that did not stop counts as a running conversion while the system reports its process alive, so the fleet starts no engine beside it. A swap reserves the start of the new model before it stops the old one; a conversion that reserved first refuses the swap, and the old model keeps serving. This supersedes the swap clause of D63. The gateway answers a load that a conversion refuses with `Retry-After: 60`. | A conversion and a model never run together, also after a failed stop. The owner keeps a model while a conversion holds the machine. Spork does not know when a conversion ends, and a retry each minute costs one answer from memory. |
| D75 | 2026-12-21 | The verdict uses the vitals samples of the last 60 seconds, and none from before the last instance ended: the least free RAM, free disk and commit limit, and the most commit charge. The GPU share and the Windows RAM come from the newest sample, which must be at most 10 seconds old. A start keeps that reading in memory when it takes the place. The kept reading is dropped when no instance may run, and it is never written to disk. | The label does not change while a person reads it, and the worst reading errs toward tight. A reading taken while a model is loaded would hold that model's memory. |
| D76 | 2026-12-21 | While an instance has not ended, a verdict uses the kept reading, and the answer says so with the basis `before_load`. With no instance, it uses the window of samples, with the basis `current`. With an instance and no kept reading, no label is given, with `no_idle_reading`. While a prep job runs, no label is given. The fit routes read the model list of the library scan, as `GET /api/v1/models` does, the engine copies that this run of the daemon has kept, the vitals samples and the coefficient table. They run no program, open no model file and search no folder. A model whose copy is not kept gets no verdict. | A person picks the next model while one is loaded, so the labels stay. A list of every model must not probe engines at request time. |
| D77 | 2026-12-21 | The Go side sends codes only. The workbench writes every word of the fit page from the codes, so an answer holds no sentence for a person. | One place holds the words of the page, and the codes stay testable in Go. |
| D78 | 2026-12-21 | Adds to D67. The daemon keeps the person's setup choices (dismissed, finished, a first reply in setup, the skipped steps) in `state\setup.json` through `GET` and `PUT /api/v1/setup`. What is done still comes from the state that the daemon reports. A file that cannot be read counts as no choice. | A second device must agree with the first, and a skip must survive a restart. A stored fact could disagree with the machine, and a choice cannot. |
| D79 | 2026-12-21 | Setup is a page at `/setup`, outside the rail. Home invites it only on a first run (no working engine, or no model that one serves) until the person dismisses or finishes it. Nothing opens it on its own. It offers Basalt only, and links the other engines and copies on **Engines**. | A new owner needs one path with one action per step. A set-up machine must stay calm, and an expert keeps every page as it is. |
| D82 | 2026-12-21 | Adds to D33. `store` has a named secret write, `WriteSecretFile` and `WriteSecretJSON`, which ignores the mode that a caller passes and makes the file owner only from the moment it exists. The engine key file of a start uses it. The other secret files are written through `store` with an owner-only mode, which gives the same access list, and move to the named write in a follow-up. A guard test fails on a raw `os` write outside `store` that is not on its allow list. | The access list is part of the creation call, so the file is private whatever its folder is. One named call is easy to review, and the guard keeps new raw writes out of the product code. |
| D83 | 2026-12-21 | A folder that Spork runs programs from (the home, `engines\` and `tools\`) is open to change when another account owns it, or when an allow entry for another account holds a right to write, delete, or change the list or the owner. Inherited and inherit-only entries count. An entry for CREATOR OWNER does not, and a deny entry is not subtracted. On Linux, the folder is open to change when its owner is not the user or root, or when its mode has a group or other write bit. A link is read as itself and as the folder that it leads to. Doctor (`home-access`) reports a folder open to change as a fail, and a read right for another account, or a list that cannot be read, as a warning. | Spork starts these programs as the user. An account that can change them runs code as the user. One list per folder is cheap and needs no walk. |
| D84 | 2026-12-21 | Adds to D83. `Ensure` refuses a home, `engines\` or `tools\` folder that is open to change, with the code `home_open`, before it makes anything inside the home. An `engines\` or `tools\` folder on a volume that keeps no access lists is refused the same way; a home on such a volume keeps the code `home_unprotected` of the run folder rule. A folder that others can only read is not refused, and neither is one whose list cannot be read. Spork never changes the list of such a folder, and no setting turns the refusal off. | A home that Spork makes passes, so only a folder that a person made by hand can fail, and the fix is one setting: a new `SPORK_HOME`, which Spork makes private. The secrets are in `run\`, which stays owner only, so a read right costs the privacy of settings and logs, not a secret. A failed read is no proof of an open folder, and a refusal on it would lock a person out. |
| D80 | 2026-12-21 | A model file is a draft when its architecture is in a closed list taken from engine source. Spork lists a draft with the kind `draft`, offers no load, leaves it out of `/v1/models`, and refuses a start or a swap with 409 `model_is_draft` before it reserves the place. No name, size, or setting makes a file a draft. | A real model hidden by a guess is lost to the person. A draft offered as a model stops the running model and then fails. |
| D81 | 2026-12-21 | Each engine start of the fleet runs in a group of its own: a named job object on Windows that allows no breakaway and does not end its processes when its last handle closes, and the process group of the first process on Linux. The state file keeps the group in the process identity, and a record without a group stops as before. A stop ends what is left of the group, also after the first process has ended by itself, and a new daemon does the same for an engine that ended while no daemon ran. Spork ends a member only with proof checked on the handle that ends it: the member is in the job and is not older than the first process, or, on Linux, the daemon still holds the uncollected entry of the leader. A stop never ends the whole job at once. A group that is not proven empty keeps the place taken: an asked stop reports `stop_failed`, and an engine that ended by itself keeps its code with the stop note. A group that no stop can reach any more (its name is gone, or a Linux group after a daemon restart) frees the place, and a restored instance says that Spork could not check for processes that the engine started. A start that cannot make or join a job runs without a group and logs a warning. A failed resume of the suspended first process ends it, and the start runs again without a group. | A worker process can keep GPU memory after its first process has ended, and two engines must never hold memory at once. A process without proof can belong to someone else. A place that no check can free would block every later load. |
| D85 | 2026-12-21 | Adds to D75. A term of the fit model can be soft: it cannot prove a failure by itself. A limit whose sum passes its capacity, while the sum of its other known terms does not, is tight and not over. For Basalt, three kinds of term are soft: the cache when `kv-pool` is unset or `on`, every term of the Windows RAM limit, and the commit charge of the reading. With a soft cache the weights take the GPU before it. The locked-RAM limit has no soft term, and a refusing term still makes its limit over. llama.cpp and vLLM have no soft term. | A Basalt pack loaded three times while its label read will not fit. Its pool grows with the conversations, so the load held far less than the 126 GiB estimate of its full-context cache (FN-47). An engine at its RAM floor runs slower and does not fail (FN-09). The reading kept before that load held a commit charge that the load could not have added to without passing the commit limit (FN-21). A label of will not fit must rest on terms that the load cannot undercut. The other engines keep their rules until a measurement covers them. |
| D86 | 2026-12-21 | The workbench pauses its event stream on `pagehide`, and when its tab has been hidden for 30 seconds. It opens the stream again on `pageshow` and when the tab shows, after a new session proof, and then reads every query again. | A browser allows six HTTP/1.1 connections to one origin for all its tabs together, and each open page holds one for its stream. Six kept or open pages took every connection, so the next page waited 12 s for a request and then showed that Spork does not answer. A page that nobody sees needs no live events, and the daemon keeps none to replay, so the page reads its state again when it shows. The 30 s wait keeps a quick switch of tabs from closing the stream. |
| D87 | 2026-12-21 | Adds to D85. The RAM tier of a Basalt load has two terms. The locked-RAM limit counts the cap (`resident-budget-gib`), because the engine checks the cap at the start and FN-46 records failures by the cap. The Windows RAM and commit limits count what the placement puts in RAM: the weights that the GPU does not hold, at least 1.5 GiB (an estimate, FN-48) and at most the cap. With no cap the tier stays unknown. A limit that is tight only by a cache that grows with the conversations shows `shorter_context` with the largest context at which each limit that holds that cache is at or below its tight threshold, or no step when no context is. | After D85 a library of eight Basalt packs read tight. Two of them were tight only because the tier counted at its cap while their weights fit on the GPU, and a load with a cap of 8 GiB put 1.5 GiB in RAM (FN-48). A pack that fits the share failed with no cap and loaded with a cap of 8 GiB (FN-46), so a pack with no cap keeps the step `set_ram_tier`. The loaded pack showed `smaller_model`, which does not help, and a shorter context does. |
| D88 | 2026-12-21 | Basalt supports Linux x86-64/WSL2 from source builds. The RTX Spark product target and the API schema stay unchanged. | Upstream publishes Linux x86-64 archives and WSL2 guidance (FN-49). Spork's adapter and installer were Windows-only. No release of Spork is built for Linux, and nothing is measured there yet. |
| D89 | 2026-12-21 | The daemon keeps the conversations of the workbench Chat, one JSON file each, and a full store refuses. The browser keeps none. | Several browsers share one daemon. A browser store shows another list in each. Deleting an old conversation without a question loses text that the owner wrote. |
| D90 | 2026-12-21 | Adds to D75 and D85. The window of samples starts 6 seconds after the last instance ended, or 60 seconds back when that is later. A start that finds no usable sample within 16 seconds of that end keeps the reading from before the load of the ended instance. Without such a reading, as after a daemon restart, it keeps none, and the labels say `no_idle_reading`. With no instance, the kept reading is dropped 16 seconds after the last end. The commit charge of a Basalt load stays a soft term. | The memory of a pack of 55 GiB was free within 3 s of the stop (FN-21). The 6 s assume that the time grows with the size, up to a share of 96 GiB. A start does not wait for a sample, because a label must not hold up a load. A hard commit charge would refuse a pack larger than the share that loaded with a cap of 8 GiB (FN-46): with the 35.2 GiB charge of the idle machine, its sum passes the commit limit of 126.5 GiB. |
| D91 | 2026-12-21 | Adds to D39. The state file keeps the boot ID of Linux with each instance. With an equal boot ID, the process ID and the start time prove the first process of an engine, whatever program it runs. With another boot ID, the process has ended, and Spork asks and stops nothing. With no boot ID, the program name must match as before. | `basalt serve` on Linux replaces itself with Python, so the program name changes while the process stays (FN-49). A start time on Linux counts from the start of the system, so it needs the boot ID to name one process. |
| D92 | 2026-12-21 | Completes D82. Every secret file is written with `WriteSecretFile` or `WriteSecretJSON`. The guard test holds two lists: the functions that must use the named write, and the functions that write through `store` without it, each with its reason. The daemon removes the temporary files in the instance folders at its start, at any age. | A new write fails the build until somebody says whether it holds a secret. Only the fleet writes in an instance folder, and it does not run at that moment. |
| D93 | 2026-12-21 | The fleet rates catalog variants before a download, on a route of its own. The call finds the copy of the engine when none is kept. | One set of rules gives the same label before and after a download. A new machine has no library model whose settings read would find the copy. |
| D94 | 2026-12-21 | Adds to D83 and D84. The Doctor fix `home-private` makes the home folder private after a confirmation, and an undo puts the old access rights back. The journal of Doctor writes to an open home; `Ensure` still refuses it. | An open home refuses every start, and the daemon does not start, so the command line is the only way to fix it. The old rights are recorded before the change, so the undo can put them back exactly. A failed change puts them back at once. |
| D95 | 2026-12-21 | Adds to D81 and D91. The state file keeps the identities of the processes that an engine started, 64 at most. A new daemon ends them when the first process of the engine ended while no daemon ran. A recorded process needs a matching process ID and creation time, and on Linux a known and equal boot ID. The program name proves nothing. A proven process that cannot be ended keeps the place taken. | A new daemon cannot reach the group of an engine whose first process has ended, and a worker can keep its GPU memory. A process that goes on is a smaller fault than the end of a process of another program. |
| D96 | 2026-12-21 | Adds to D74 and D81. The converter of a prep job runs in a group of its own. Prep ends the group before it verifies a pack. A group that is not proven empty fails the job and keeps its work folder. A known member that still runs counts as a running conversion. A group that no stop can reach counts as ended. Prep saves no member. | A process that goes on can write in a pack after its hash check, and it holds memory. After a daemon restart, a saved member would need a proof of its own. |
| D97 | 2026-12-21 | Adds to D87. A Basalt load with no cap has a known RAM tier in one case: no plan, no resident cache, a pack of at most 61.9 GB whose weights fit on the GPU, Windows sees 45 to 48 GiB, and the GPU share is at least 78 GiB. The tier counts as the most RAM that a recorded load locked, and it is a soft term in every limit. The disk limit counts the disk with less free space of the models disk and the home disk. A disk with no reading is left out. | One pack of 61.9 GB loaded there with no cap (FN-46), and its label was tight. The rule extends that to smaller packs. The tier of that load was not recorded, so the count is high, and as a soft term it can make a label tight but never will not fit. The place of an engine's cache is not recorded, so either disk can hold it. At the 96 GB split the same pack failed with no cap, so the rule does not hold there. |
| D98 | 2026-12-21 | Adds to D92. The guard compares the text of each allowed write, the fields of each plain file, and the callers of a plain writer that takes any bytes. A write function of `store` is called directly or through an unexported struct field. A write to the settings file of another program keeps the access rights of the file. A file that gets a gateway key is owner only until Undo, which puts the recorded rights back. Apply and Undo first remove the temporary files that Spork left in that folder, at any age. | A count does not show that one write replaced another. A key in a file that other accounts can read is no secret. The content is written owner only before the rights come back, so a crash leaves the file too closed and never too open. One lock covers these writes, so a temporary file there is a leftover. |
| D99 | 2026-12-21 | The settings of a conversation are stored with it. A save that leaves them out keeps them. | A page that was open during an update does not know them and would erase them. |
| D100 | 2026-12-21 | Adds to D74, D91 and D96. The preparation record and the run file keep the boot ID of Linux. A record of another boot has ended. A run file of another boot reads as no daemon. | A start time on Linux counts from the start of the system. |
| D101 | 2026-12-21 | Adds to D80. A start or a swap to a model whose architecture the engine copy does not know is refused with 409 `model_not_supported`, before the place is reserved. Spork reads the program files of the copy and runs nothing. It says that the copy cannot load the model only when a name that every release holds is found in the files, and the model's name is absent from all of them. Every other result is silent. `ignore_unsupported` skips the check at a start. A load on demand never skips it. | A table by version is wrong for a fork and for each release after the release of Spork. A wrong "cannot run" hides a model that works, so every doubt is silent. |
| D102 | 2026-12-21 | Adds to D9 and D88. A vitals sample names Linux as its system. On Linux the fit model leaves out the commit limit when the system does not enforce it, never runs the page-file rule, and leaves the locked-RAM limit unknown. A verdict lists only the limits that apply. The panel shows the free RAM step, not the page file step, for a binding commit limit on Linux. | Linux hands out memory past `CommitLimit` by default. A separate GPU has its own memory. The page-lock ratio and the page-file rule are measured with the Windows driver, so they can prove neither a pass nor a failure on Linux. |
| D103 | 2026-12-21 | Chat turns thinking off with `reasoning_effort: "none"`. After a load, the adapter compares the prompts that the engine renders with and without the field. The instance carries the result as `thinking_switch`. | A list of model names goes stale. An engine's list of levels names `none` for models that still think, so a list cannot show the switch. |
| D104 | 2026-12-21 | A person replaces the loaded model through a queued instance on the start route. The fleet checks the request first, and then waits for the replies of the old model while the gateway holds it. The unload comes after the wait, and a cancel before it unloads nothing. Rejected: a swap route with its own object, and a wait without a hold. | The queued instance needs no new route, and the existing lists and events show it. A wait without a hold can last for ever, because new requests extend it. |
| D105 | 2026-12-21 | Adds to D30 and D31. A workbench session is a credential for one run of the daemon. The browser turns the session token into two HMAC keys that Web Crypto makes not extractable, keeps them in IndexedDB, and drops the token. The daemon makes a run challenge at each start, in memory only, and gives it with the session proof to a caller that names a session. A credential is the public session ID, a dot, and the access signature of the run and the host. The access key differs from the session proof key, because the ping route signs any challenge with the proof key. Ending every session at each start was not chosen. A tab that is open during the update signs out once. | A copied token opened the workbench after a stop. Ending every session at each start asks for a sign-in after each restart and update, which is a new step. An ECDSA key pair adds a public key to both sign-in routes, a renewal and a route, and it stops nothing more in this attack. |
| D106 | 2026-12-21 | An adapter takes the prompt progress of a build from an option that is newer than the request field. The gateway does not count a progress chunk as the first byte. | No help text names a request field, and a version number alone does not describe a fork. A build between the two shows no progress, which is safe. A progress chunk is not a token, and the first-token time and the speed on the Usage page come from the first byte. |
| D107 | 2026-12-21 | Adds to D88 and D102. On Linux, Doctor leaves out the checks of Windows facts. It warns about the commit limit only when the overcommit mode was read and is 2. | A check that can only say that the system is not Windows helps no one. With the default mode, a charge above the limit is normal. |
| D108 | 2026-12-22 | Adds to D98. The record of the rights on Linux holds the group. A file whose group or access list cannot be kept stays owner only, unless the group makes no difference. Spork sets the rights only on the file that it wrote: a link, or a file with other content, is not changed. | The rename gives the file the group of the writer. A change by path can reach another file. |
| D109 | 2026-12-22 | Adds to D98. Undo gives only the rights that the file had before the setup and still has. A file that is owner only as Spork left it gets the first rights back. Undo gives owner-only rights to a file whose restored content has a value in the key field of the tool, or a gateway key anywhere, whatever the record says. A value that the person had in that field before the setup also keeps the file owner only. | A user or a tool can change the rights after the setup. Too closed is safe, too open is not. |
| D110 | 2026-12-22 | The daemon refuses to start with `state_unreadable` when the state file of the fleet exists and cannot be read. It moves, removes and saves nothing. A damaged file is moved aside, and that start removes no instance folder. | A held file can name an engine that runs. An empty fleet would forget that engine, start a second one beside it, and overwrite the record. A closed fleet would need an unknown state in every service that asks what is loaded. |
| D111 | 2026-12-22 | The gateway holds a request body once, as a list of chunks that one budget of 256 MiB charges for all requests together. The scan reads the `model` and `stream` fields from the chunks and copies no text longer than 4 KiB. A chunk goes back to the budget when the gateway has sent it to the engine, and the rest goes back when the request ends. A request that does not fit gets 503 with `gateway_busy` at once and does not wait. | A body that is read into one buffer and decoded again copies a prompt about three times. A limit for each request does not bound the memory of many requests. A wait for free budget holds connections, and requests can wait for each other. |
| D112 | 2026-12-22 | The rail has seven pages. Discover and Engines are tabs of Models, at `/models/discover` and `/models/engines`. The old addresses redirect, with their query and fragment. Usage leaves the rail and stays at `/usage`. | A new owner must see at once which page to open first. Home shows the usage, but only the Usage page has the request log and the clear. |
| D113 | 2026-12-22 | Adds to D91 and D95. A recorded process that Spork cannot prove is left alone, and its instance ends with the code `left_running`. On Linux, every stop of a recorded process needs a known and equal boot ID. A take-over without one saves the boot ID of now. | A record of an earlier build has no boot ID, and a process that goes on is a smaller fault than the end of a process of another program. |
| D114 | 2026-12-22 | Adds to D110. A file that was not read is unknown, and no store writes over it. The daemon starts without it: a store refuses a change, or keeps new entries in memory and joins them later. This decision adds no other file that stops a start; the state file of the fleet still does. Rejected: a refused start for every store, and a save under a new name. | A held file is a passing state. A usage file must not keep a person out of a model. |
| D115 | 2026-12-22 | Adds to D101. A load on demand finds its engine copy and checks the architecture before the gateway waits for the replies of the loaded model. Only the copy that the start takes can refuse the load; the copy that the model list assumes cannot. The start checks again. | A drain holds new requests back from the loaded model for up to 30 seconds, and a refusal after it disturbs replies for nothing. A search for a copy can take seconds, so the gateway reads the place again after it. |
| D116 | 2026-12-22 | Adds to D98. Spork writes a gateway key into a settings file only after it proved that a file in that folder can be owner only. Without the proof, Apply is refused before the key exists. No confirmation goes around it. | A key in a file that other accounts can read is no secret. A list of file systems gets old, and a new file shows what the volume does. `spork launch` needs no key in a file. |
| D117 | 2026-12-22 | Adds to D114. A load is refused while the saved launch settings of its model cannot be read, before anything stops. Rejected: a load with the defaults and a warning in the log. | A load with other settings than the saved ones changes what a person configured, and nothing on the screen says so. |
| D118 | 2026-12-22 | Changes D101. A copy counts as readable only when one program file holds every anchor, each as a text of its own. A name in any file still counts as known. The anchors of llama.cpp do not occur in the tokenizer or chat-template sources of b13595 that were read. | Anchors that are spread over files, or that are the ends of other texts, do not prove that the table is there. If a release moved the table, every real name would read as absent. |
| D119 | 2026-12-22 | Adds to D115. The pin of the loaded model is checked first in the preparation of a load on demand, before the search for an engine copy and before the gateway waits for replies. The swap checks it again. A model that drains is loaded, so a key of the scope `inference` gets `model_busy` for it, not `key_scope`. | Each request for another model held new requests back from a pinned model for up to 30 seconds, and then failed. The pin needs no search, and no engine copy changes its answer. |
| D120 | 2026-12-22 | Adds to D39, D110 and D113. A key file of a ready engine that exists and cannot be read stops nothing and removes nothing. The instance waits in the state `starting`, the state file keeps it as `ready`, and Spork tries the file every 2 seconds with no limit. When the file reads, the take-over runs again from its first check. A missing key file is still a lost engine. The key check of a gateway request makes one try and does not wait. Rejected: a refused start, and the code `left_running`. | A held file is a passing state, and a model load is expensive. The fleet knows this engine, so one file must not keep the workbench closed. A wait under the lock of the key check delays every request. |
| D121 | 2026-12-22 | Changes D111. One eighth of the budget, 32 MiB, is only for bodies of at most 1 MiB. A body from which no byte arrives for 30 seconds ends with 408. Rejected: a share for each key, and a second budget. | A few large bodies could fill the whole budget, so the reserve keeps a part that they cannot use. While no key exists, there is no key to count. A second budget raises the memory that the gateway can hold. |
| D123 | 2026-12-22 | The gateway passes a query name to an engine only when it is on a list. The list holds `beta`. Other names are dropped and not refused. | A client can put a key in the address, and an engine can log it. A refusal would break a client that adds a name of its own. |
| D124 | 2026-12-22 | Adds to D104. A stop with `while=queued` cancels a queued load only while `replaces.unload` is `not_started`. After that it answers 200 with the instance, and the load goes on. A plain stop ends the load at any time. Rejected: a cancel that keeps the old model, and a cancel that is only reported. | The stop of an engine cannot be taken back, so a cancel after it left no model loaded. The fleet decides under the lock that marks the unload, so no request falls between the check and the mark. |
| D126 | 2026-12-22 | Adds to D119. A load on demand that the pin of the loaded model refuses answers 503 `model_load_failed` with the class and the code `model_pinned`, and with no `Retry-After`. Rejected: 409 with a code of its own, and a longer `Retry-After`. | A retry fails until a person removes the pin or unloads the model. The code stays, because clients read it, and the class says what to do. |
| D127 | 2026-12-22 | Adds to D112. An engine and a Hugging Face repo have an address in the query: `/models/engines?engine=<id>&version=<v>` and `/models/discover?repo=<owner>/<name>`. An address of a repo asks the Hub when it opens. An arrow key on the tab row replaces the history entry. | The daemon answers 404 for a path with a dot, so a query carries the name. An address holds only an engine ID, a version or a public repo name, never a search, a path or a key. |
| D128 | 2026-12-22 | Adds to D110 and D114. A password file that cannot be read refuses the sessions of other devices and the password sign-in with 503 `state_unreadable`, and it ends no session. A damaged password file still counts as no password. | A held file must not decide who gets in, and it must not end a session that is still good. A 401 makes the workbench drop a session that is still good. Rejected: the last known password stamp, because a cleared password would still admit a session. |
