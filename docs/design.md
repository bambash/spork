# Spork design

Spork runs Basalt on RTX Spark and on Linux x86-64 with an RTX Blackwell GPU, and loads
models on demand. This document defines the
product and architecture. See [decisions/](decisions/README.md) for the decisions and
their reasons, [roadmap.md](roadmap.md) for the plan,
[field-notes.md](field-notes.md) for the machine knowledge, and [brand.md](brand.md) for
the look and voice.

When code and this document disagree, fix one in the same pull request. The code is wrong
or this document is stale.

## 1. Product

### 1.1 Who it is for

Spork has three targets, in this order (D1460, D1570):

1. **RTX Spark.** The laptop runs Windows 11 on Arm with an NVIDIA N1X SoC. Firmware gives
   part of the shared memory pool to the GPU.
2. **Linux x86-64 with an RTX Blackwell GPU**, also under WSL2. The GPU has its own memory.
   Spork runs only Basalt there.
3. **RTX Spark with Linux on Arm64 under WSL2.** Spork runs only Basalt there. D1570 lists the
   limits of 2026-12-23, and D1573 says how Spork recognizes the machine.

The owner runs large language models locally and connects coding agents and chat clients to
them. A request names a model, and Spork loads it.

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
- Machines other than the three targets of section 1.1. Linux on Arm64 without WSL2 is one of
  them. Spork makes no promises there.
- llama.cpp, vLLM and proposed launch settings on Linux.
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
| `internal/api/openapigen` | The generator of `internal/api/openapi.json` and of `web/src/api/routes.gen.ts`. A build tool; the program does not hold it. |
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
| `internal/modelname` | The names that a request can use in the `model` field: the order of the names, the shape of a short name, and the name that the model list shows for each model. It imports nothing from Spork. |
| `internal/version` | The build identity. |
| `web/` | The workbench source (TypeScript). |

Dependency rules:

1. A package imports only packages **below** it in this table.
2. `events`, `httpguard`, `api/proof`, `webui`, `winsys`, `apitypes`, `units`,
   `modelname` and `version` import nothing from Spork. `store` imports `winsys` and nothing else from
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
recipes\                an empty folder; the recipes are in state\model-settings.json
engines\<engine>\<version>\   managed engine installs
engines\basalt\<version>\spork-cublas\   on Linux, the two cuBLAS libraries and NVIDIA's licence file, which the loader of Basalt searches first
engines\.staging\<job>\   the download and the unpack of an install that runs
tools\uv\<version>\    the pinned uv that Spork manages, with the SHA-256 of its program
tools\python\          the Pythons that uv installs for the environments of engines
logs\                  daemon log, one log per engine start, job logs (rotated)
logs\installs\         the output of uv and of the doctor of an engine, per install
cache\                 release feeds (cache\releases), the cache of uv (cache\uv), catalog, model cards, the options of the vLLM copies (cache\engine-options.json)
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

A stop writes the last uses of the API keys that still wait in memory, after the gateway has stopped. It tries a held file for about one second. When the file still cannot be read, it stays as it is, and those uses are lost. A clear of the usage history also deletes a day that was not read, because the person asked for it. A day that another program holds can stay. The clear then deletes each day that it can and answers 503 `usage_not_cleared` with the names of the files that stay. See decision D1409.

The download list is read again every 2 seconds while it cannot be read. Until then each download route and the delete of a model answer `state_unreadable`. While no download runs, Spork tries a failed save of the list again every 2 seconds. A running download saves the list again when the state of a file changes and when it ends.

A download whose side file cannot be read stops and keeps its part file. A damaged side file starts the download from zero.

While the password file exists and cannot be read, no session ends. These answer 503 `state_unreadable`:

- A request with a session of another device.
- A sign-in with the password.
- A sign-in with a live login code of another device.

This machine and the admin token work. A damaged password file counts as no password.

The key file of a ready engine follows the same rule. While it exists and cannot be read, the engine keeps running, its instance has the state `starting`, and the fleet tries the file again every 2 seconds. The key check of a gateway request reads the API key file once and does not wait.

The admin token file is read before the daemon serves. A token file that cannot be read stops the start with `state_unreadable`, and Spork writes no new token. A damaged token file is replaced, and every session ends. See decision D1386.

A state file of the fleet that was read and is damaged is moved aside
as `state\fleet.unreadable-<UTC time>.json`, and the instance folders stay until a start
reads a good state file. When the file cannot be moved, the daemon does not start (`state_unreadable`), and the file stays. See decisions D110 and D1386.

### 2.4 The control plane

- REST under `/api/v1`, JSON only, plus one server-sent event stream at
  `/api/v1/events` for live data (vitals, fleet changes, job progress).
- The wire types live in `internal/api/apitypes`. `web/src/api/types.gen.ts` is generated
  from them. CI fails when the generated file is stale.
- `internal/api/openapi.json` describes the control API in OpenAPI 3.1. It is generated from `routes.go`, the records in `operations_*.go` and `apitypes`, and CI fails when it is stale (D1602). CI also compares the routes of `docs/api.md` with it (D1603-3).
- `web/src/api/routes.gen.ts` holds the method, the path and the types of each route for the workbench, by operation ID. The same generator writes it, and CI fails when it is stale (D1603).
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
  each with the port. A public address and the host name of the machine are no hosts: no certificate names them. The further addresses of `network.addresses` join these hosts, each with the port, and the certificate (D1483). A request under one of them never counts as a request of this machine, also from loopback (D1483). The daemon reads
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
  fleet checks its pin, finds the engine copy, checks that the copy can load the
  new model, and checks that the new model does not have the label "will not fit" and has no known
  failure on this kind of GPU memory (section 6.2).
  A load that this check refuses waits for no reply, and the model that runs takes
  requests all the time. While that model drains, a key of the scope `inference` gets
  503 `model_busy` for it.
- A request for a model of another engine that is not loaded starts, unloads, drains
  and waits for nothing, unless a load of that model runs already, such as one from the
  workbench: then it waits for it. Otherwise it gets 409 with the code
  `model_not_on_demand` at once, also when it asks for a stream, with no `Retry-After`.
  An empty list turns the load on demand off. The Settings page changes the list, and
  the gateway follows it at the next request (decision D44).
- The `model` field resolves in this order, and the first step that matches wins (D1064):
  1. The model ID or the served name of a loaded instance. A name that another listed
     model has as its short name gets 409 `model_ambiguous`.
  2. The model ID of a model in the library.
  3. The served name or the short name of exactly one ordinary model.
  4. The same name of two or more ordinary models: 409 `model_ambiguous`. Nothing loads
     or stops.
  5. The served name of exactly one draft, and of no ordinary model: the draft refusal.
  6. The whole text names no model, and it has a colon: split it at the last colon. The
     first part resolves by items 2 to 5, so the served name of a loaded instance does not
     count for it, and the second part names a recipe (D1440-3).
  7. Nothing: `model_not_found`, or `no_model_running` when nothing is loaded. While the
     file of the short names cannot be read, 503 `state_unreadable`.
  A request can reach a model when it is loaded, when a load of it runs while load on demand
  is on, or when load on demand can load it (on, its engine loads on demand, and the engine
  copy can load the model). For a model that a request can reach, an unknown recipe gets 404
  `recipe_not_found`. For any other model, a name with a recipe gets the answer of its plain
  name (D1440-3).
  The short name is a fact of the model that the owner sets, in the facts file (D47). The
  gateway writes the served name into a request that used a short name, because the
  engine knows only the served name (D1064-2). The rule lives in `internal/modelname`.
- A load on demand that fails answers 503 with the code `model_load_failed`. The error
  object holds the failure class and code of the fleet as `failure_class` and
  `failure_code`, the time as `failed_at`, and one sentence that names no path, host or
  log line. While the fleet remembers the failed load of a model (section 6.2), a request
  for that model gets this answer at once, without `Retry-After`, also when it asks for
  a stream, and nothing is loaded or unloaded. A refusal of the class `out_of_memory` has a `Retry-After` with the seconds until the next try (D1697).
  A refusal for a pin has the class `model_pinned`, no `failed_at` and no `Retry-After` (D126).
  A refusal for the fit has the class `model_wont_fit`, and it has neither of them too (D1508).
  A refusal for a known failure has the class `model_known_failure`, by the same rules (D1557).
  A stream that waits has the status 200 already, so it gets the error as its last event. The log
  hold the status 503 (D1458). The usage record exists when the load had an instance. A load
  that ends before it has one is in the log only.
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
  - `known_failures`: the codes of the known failures of the model on the kind of GPU memory of this machine (D1517-2). It is left out when there is none.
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
  gets 503 with the code; any other reply loses its connection. On `/v1/responses` the stream gets the events `error` and `response.failed` instead, both with the code `server_error` (D1696). The gateway holds the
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
  interfaces at the time of the bind, each with the port. On the network it also admits each further address of `network.addresses` (D1483). It admits no link-local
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
  64 KiB, and each step has those 30 seconds. A step is one read of at most 64 KiB, and it can end before that when less has arrived (D1407). In each case the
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

When `nvidia-smi` does not answer in time, the profile keeps the GPU and the other devices of its last answer and gives the time of that answer (D1560).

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
| Basalt | Release archive and a signed manifest | Signature of the manifest with the pinned public key, then SHA-256 of the archive | On Windows on Arm, cuBLAS libraries beside the binary from a known copy or NVIDIA's pinned archive; on Linux, cuBLAS libraries in the folder `spork-cublas` of the copy, from the folder of `engines.cublas_dir`, the system, a known copy, or NVIDIA's pinned wheel (D1574); a Python environment made with `uv sync --locked`; the engine's own `doctor` |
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
it takes them from the folder of `engines.cublas_dir`, the system, or another copy that Spork installed, and
downloads NVIDIA's wheel of them only when none of these has them (D1574).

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
2. Check the free space (twice the archive, plus the Python environment of the engine: 4 GB for Basalt, and the cuBLAS
   libraries when the install lends or downloads them on Linux) and the driver:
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
   size and the SHA-256 of each file against the pin. On Linux, the step puts the two libraries into the folder
   `spork-cublas` of the copy, the folder that the loader searches first (D1574-2). It takes them, in this order,
   from the folder of `engines.cublas_dir`, from the system when its loader cache lists both libraries, from a copy
   that Spork installed and whose files have the pinned SHA-256, and otherwise downloads NVIDIA's wheel
   `nvidia-cublas` 13.11.0.59 from PyPI, pinned by its address, size and SHA-256 (D1574). It downloads only in an
   install that a person starts. A release that names a CUDA major other than 13 downloads nothing, and the doctor of
   the engine checks the system; a missing library ends the install with `cublas_not_found`. Record the SHA-256 of each file and the folder or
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
is not a default copy that can run. A default copy that cannot run can be removed, also when it is
the only one (D1642). Spork never deletes an adopted copy. The folder goes first, and the record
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
- **Scan**: Spork scans the model folders once in the background when it starts, and again at
  each list. A scan goes on when the client that asked for it leaves, and the next scan uses
  what it read (D1678-2).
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

The label rates the load, not the longest conversation. On Windows with a GPU that shares its memory, a Basalt cache that grows with the conversations counts as the pool that a load takes, at most 3 GiB (FN-47, D1294). On every other machine the fit counts the cache of the whole context.
On the same machines, a Basalt pack whose catalog entry gives the size that the engine loads places that size instead of the file size (D1294-2). On the same machines, the search for the longest conversation that fits uses the measured cache of the catalog, up to the longest measured conversation, for a load with no more slots than the measurement (D1749).

Basalt keeps a part of some packs in RAM, and it keeps all text weights of other packs in the GPU memory. The catalog gives the least size of those weights for a pack where it is known. On a GPU with its own memory, a pack whose number is larger than the GPU memory will not fit. For any other pack, and on a machine that shares its memory, the rule does not run (D1459).

On a GPU with memory of its own, a Basalt pack can be larger than the GPU memory and the available RAM together. Basalt then reads a part of it from the disk while it replies. The verdict says so with the reason `weights_exceed_memory`, and the label stays as it is, because the load can still fail (D1517-3).

The disk limit reads the disk of the models folder and the disk of the home folder, and counts the one with less free space. A disk with no reading is left out. The place of an engine's cache is not recorded, so either disk can hold it.

`GET /api/v1/catalog/fit` rates the catalog variants before a download. It uses the machine reading, the proposed settings, and the rules of the library labels, and it treats the files as on the disk. The setup page compares the download size with the free space of the models disk by itself. The setup page shows the label, and a pick that will not fit is not the first pick while another one can be downloaded. On a GPU with memory of its own, Setup shows first the picks with no mark that do not say Will not fit, which include a pick with no label. Then it shows the picks with a mark, then the picks that will not fit. A mark says that a pick reads from the disk or has a known failure. The mark of a known failure stays until a measurement of a later Basalt shows the fault gone. The mark of a disk read comes from the fit reading of the moment. The picks show when the machine read and, on a GPU with memory of its own, the first fit answer are in. Until then the step reads as it does while the catalog loads. The rows keep the order of the first answer, so a later answer changes the labels and the marks, not the places. No pick is left out (D1517-4).

The Discover tab shows the label on each card and reads the numbers of a card when a person opens them. A label that the daemon cannot give reads as not known, with the reason. The label covers memory only, and it changes neither the order of the cards nor their download.

`GET /api/v1/catalog/fit/{id}` returns the verdict of one variant with its arithmetic, from the same rule. Both routes, and the verdict of one library model, can search for an engine copy that is not kept. The list of the library never searches. One search runs at a time, a search that finds none stands for 10 seconds, and a request that waits stops with its context.

While a model is loaded, the labels use the reading from before its load. The state file of the fleet holds that reading, so the labels stay after a restart of the daemon (D1517). After a restart, the daemon does not use the reading of an engine that has ended.

### 5.3 Catalog and rules

Model knowledge is **data, not code**: a versioned catalog with a schema.

- An entry names a family, its variants, where to download them, the engine and recipe
  defaults, the memory facts, measured speeds, and the provenance of each claim
  (device, memory share, driver, engine version, date).
- The memory facts of a variant are its context length and cache shape, as the metadata of its files states them. They can also hold the size of the weights that the engine must keep in the GPU memory. A variant without them gets no label before a download. They can also hold the size that the engine loads, when it is smaller than the files (D1294-2). They can also hold measured sizes of the conversation cache (D1749).
- A variant can name a known failure: its code, the engine version, the kind of GPU memory and the source. The entry is removed when a later engine version is measured without the fault (D1517-2). It refuses a load on demand that would unload another model, and no other load (D1557).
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

Spork keeps the launch settings that are saved for each model, and its named recipes, in
`state\model-settings.json`: at most 512 models and 1 MiB, and the model whose settings
changed longest ago leaves first. A model has 16 recipes at most. A clear of the saved settings
keeps the recipes (D1440). A save is checked against the schema of the engine, as a
start is. When the daemon reads the file, a saved value that the engine no longer takes
stays in the file, a start leaves it out, and the settings route reports it. An entry that
holds only the ignore flag of the proposal counts toward these caps, like any other entry.

Every start follows one rule, whether it comes from the workbench, the command line or the
load on demand of the gateway:

1. A start that names settings uses those, and nothing of the saved settings or of the
   proposal.
2. A start that names a recipe uses the settings of that recipe, and nothing of the saved
   settings or of the proposal.
3. A start that names no settings and no recipe uses the saved settings of the model.
4. A start that names no settings and no recipe, for a model with no saved settings, uses the
   values that Spork proposes for the machine and the model, unless the owner ignores the
   proposal.
5. When the settings then hold no context length and the model states one, Spork sets the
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
rule 5 owns it, on every machine. Two rules may set one setting in disjoint bands; the first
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
  is checked before the gateway waits for replies, and again in the swap. The fit of the new
  model is checked at the same two places, and only "will not fit" refuses the load (D1508). A known failure
  of the new model on this kind of GPU memory refuses the load at the same places, when another model
  would be unloaded (D1557).
  The model and the recipe name a load on demand. The loaded model with another recipe is swapped
  by the same rules: the pin, the fit with the settings of the recipe, and the wait for replies
  (D1440-2).
- **Idle unload**: one idle time for every model, off until the user sets it on the Models page. A request in flight counts as a use. A pinned model is never unloaded for idleness and never evicted; a person can still unload it. The fleet names the reason of a stop that it made by itself.
- **Re-attach** after a daemon restart: a ready engine is taken over when its identity is
  proven, its adapter exists, the fleet's own key file reads, and the engine answers as
  ready on its port. The process ID and the creation time must match the state file. On
  Linux the boot ID must match too, and the program may then differ, because a launcher
  can replace itself with another program (D91). Without a boot ID, as on Windows, the
  program name must match. When the record does not prove the process, the server on the port must also refuse a request without the key of the instance and take the same request with it (D1381). This is the case of a Linux record without an equal boot ID, not of Windows: a Windows record has no boot ID, and its stamp proves the process. When the process table cannot name the program, a proven identity and this answer take the place of the program name. When the record does not prove the process and the table cannot name the program, the process is left running, and no key question is asked. With another boot ID, the process of the record ended with the earlier run of the system, so Spork asks and stops nothing and shows the instance as stopped (D91). The question to the port comes after the identity check. A
  process whose identity does not match is left alone. When a process of the record still
  runs and is not proven, the instance ends with the code `left_running`. Its message gives
  the process ID, the program name and the way to end it. On Linux, a stop of a recorded
  process needs a known and equal boot ID, and Spork signals no process on its ID and start
  time alone. The fleet waits for the end of a left process and then removes the warning. A
  left process does not keep the place. A take-over on Linux without a boot ID saves the one
  of now. A key file that exists and cannot be read is not a failed check. The instance waits in the state `starting`, holds the place, and gets no request. When the file reads, every check runs again from the first one. A proven engine that fails a later check is stopped, and a missing key file is such a failure. An engine whose program was not read is left running instead: a take-over never stops it. Idle unload counts from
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
- **Left processes** (D113, D1381-2): the message names the processes that still run, and the
  fleet builds it again after each end and at a restart. When the fleet leaves an engine running,
  and at each restart, it reads what the first process started, unless that process runs another
  program. A left process does not count as a use of its model or engine copy, so Spork does not
  refuse a delete. On Windows, a file that the process holds stays.
- A failed start is classified (out of memory, missing library, bad setting, port in
  use, crash) and the user gets the next step, not only the log. The fleet stores an advice
  with the failure: the cause, the next step, one action, and the indexes of the log lines
  that are expected noise (FN-55). A refusal of `launch_refused` or `no_free_port` carries
  one too.
- **A swap that fails.** A load on demand unloads the ready model in its place (stop
  reason `swap`). When the new model fails before it is ready, the fleet starts the
  unloaded model again with the launch settings that its instance ran with, sent as named
  settings, so a change of the saved settings does not change them. The name of its recipe comes
  back with it when the settings are those of the load. An instance that an earlier daemon started,
  and that shows no settings, comes back with the saved settings and no name. It does so once, only
  for a load on demand, and only when no other start took the place in between. The
  instance that comes back has the start reason `swap_failed`; an instance of a load on
  demand has `on_demand`. The gateway request that caused the swap gets its failure answer
  without waiting for the model to come back. A load that a person starts in the workbench
  or with the command line brings nothing back.
- **A failed load on demand is remembered**, in memory only, by model and recipe: the failure class
  and code, the time, and what the load depended on: the stamp and the size of the model
  files as the library last read them, the engine copy (program and version), and the
  launch settings. While these stay the same and the failure is younger than 15 minutes, a
  load on demand of the same model and recipe starts and stops nothing. For the class `out_of_memory` the time is 5 minutes (D1697). Only a failure that repeats marks
  a model: the engine ended, or reported a failed load, before the model was ready, and
  the class is not `port_in_use`. A readiness timeout, a stop and a busy fleet never mark.
  A load on demand whose start the engine adapter refuses before a process starts marks the model too.
  A start from the workbench or the command line always tries; a start that becomes ready
  clears the mark; a restart of the daemon clears all marks. The fleet keeps 256 marks at
  most, and the oldest leaves first.

- **Memory of the loaded model.** While an instance is ready, the fleet reads once at the start of the
  ready state and then every 60 seconds what the processes of its engine hold: the dedicated GPU memory
  as Windows counts it for each process (`gpu_memory_bytes`). The working sets (`ram_bytes`) are read
  too, but Spork shows no RAM number on Windows for now. Each number is null without a reading. The
  state file keeps neither, and a daemon that takes an engine over reads again (D1312).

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
- The saved usage history has one row for each hour, model, and key ID (D1732). A key ID is random
  and holds no part of the key. The history keeps no name of a key.
- The first token of a stream is the first event that holds a text, a reasoning text or a
  tool call. An opening event with no text, a report of the prompt and an error do not count.
  The reply speed starts at that event. A stream with no such event has no first-token time
  and no speed. A stream whose first token is a tool call with no text in its event has no
  speed either (D1544).

## 7. Security and privacy

### 7.1 Threats Spork defends against

| Threat | Defence |
|---|---|
| A web page in the user's browser calls the admin API or the gateway | Host allow-list, Origin check, JSON-only bodies, no CORS headers. The admin API also needs a bearer token, which a browser never sends on its own |
| Another user on the same machine | The admin API needs a token. The token file, the session list and the key files are readable by the owner only. The control listener and the gateway hold their addresses with exclusive use, so no other program shares an address with Spork while Spork runs. The workbench keeps its session in browser storage, which is scoped to the port, and not in a cookie, which is not |
| Another program that takes Spork's port after Spork has stopped | The command line and the tray prove every connection before they send the admin token. The workbench asks for a proof after a page load, after a failed request and when the event stream breaks. A credential works for one run of the daemon, so it ends with the run. Every session ends when the daemon did not stop cleanly, and each one 30 days after its last use |
| A script injected into the workbench | The workbench shows model cards, logs, file names and model output as text: no raw HTML, and no HTML from Markdown. As a second line, the content security policy allows scripts, styles, fonts, images and connections from the workbench's own origin only. It allows no inline script, no inline style, no worker and no form target. The API server sets it on every answer that it writes, and a browser check runs every page and the sign-in pages that it can reach under it. The Go HTTP library answers a malformed request or too large headers before the API server runs. Those answers carry no policy. They are fixed plain text and hold no document |
| A machine on the network | The control listener binds the network only with `control.host` = `0.0.0.0`, `control.lan` true and a workbench password (D40). It then answers only under the addresses of the machine, over HTTPS only (D61). A device signs in with the password, with at most 5 wrong tries a minute. A session made over plain HTTP from the network is limited and ends at the first start after the change. A session made over HTTPS has every right of a session of this machine. The gateway binds the LAN only with `gateway.lan` and at least one API key, and then every request but the health check needs a key (D37). The addresses of `network.addresses` join the hosts and the certificate, and a request under one of them never counts as local (D1483) |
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

Before Spork creates a gateway key for a settings file, it proves that a file in that folder can be owner only. It writes the copy of the settings file, or an empty one when there is none, and reads the access rights back. Without the proof, Apply is refused with `integration_cannot_apply`, creates no key and leaves the integrations journal as it was. Every failure on the way to the proof gives that answer, whatever error the file system reports (D1389). The answer names `spork launch`, so a tool can have its key in its file only when that launch works without the file (D1389-2). On Windows, Spork also reads whether the volume keeps access lists. When it keeps none, the integration shows as set up by hand. Linux and macOS have no such flag, so the preview says that the check comes at Apply. On Linux and macOS the proof is the mode of the file and its owner. On Linux, an access list gives no right beyond that mode. macOS is not a release target: the proof there does not read an extended access list. After a write, Spork says that only your account can open a file only when it has read that back. Before the write, the preview says it for a volume that keeps access lists, and Apply proves it before the key exists. The proof is what the system reports: Spork does not see a server that reports rights and does not enforce them.

### 7.4 Network traffic

| Traffic | When | Can be turned off |
|---|---|---|
| Engine release feeds: `api.github.com`, or the host of the repository that the owner sets for an engine | 2 minutes after the daemon starts and then daily; and when the user asks on the Engines tab | Yes: `updates.check` turns off the daily check |
| Hugging Face API: search, repos, model cards | When the user searches or opens a repo | Not used unless the user acts |
| Hugging Face downloads, and the file-storage hosts that the Hub redirects a download to | When the user downloads. A download that was running or queued resumes when the daemon starts | Pause or cancel the download |
| Engine archives from the release pages of the repository of the engine on `github.com`, or the host of the repository that the owner sets | When the user installs or updates an engine | Not used unless the user acts |
| The pinned `uv` from `github.com/astral-sh`, and the Python and packages that `uv sync` fetches for the lock file of a Basalt release | During a Basalt install | Not used unless the user acts |
| NVIDIA CUDA redistributables (`developer.download.nvidia.com`): the cuBLAS archive of Basalt on Windows on Arm | During an install of Basalt that the user starts, only when no known copy has the libraries | Not used unless the user acts |
| NVIDIA's cuBLAS wheel on PyPI (`files.pythonhosted.org`): the cuBLAS libraries of Basalt on Linux | During an install of Basalt that the user starts, only when the system, the folder of `engines.cublas_dir` and the other copies have none | Not used unless the user acts |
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

**Notifications.** A fact that the owner should act on, such as a load that failed, or a
download or a conversion that ended, becomes a notification. A new one shows as a popup on the
page that is open, and stays in the list of the notification button until it is dismissed. The daemon
sends a kind and parameters, never words: the workbench writes the title, the text and the
button of each kind from its string table, so every word follows brand.md and no text of
the server becomes markup. A notification has a key that names its fact. The same fact
raises one notification, and a dismissed key keeps it away for 30 days. A source withdraws
a notification whose fact is no longer true. A parameter is a name of at most 200 bytes,
never a path, a secret or a prompt. The reason of a failed conversion is a parameter too. It
holds no path of a folder, and it is cut to the same limit (D1645). Spork shows no notification
of the operating system and plays no sound.

**Conversations.** The Chat page keeps a conversation through `/api/v1/chats` (section 7.5). It makes the conversation when the first message is sent and saves it when a reply ends, in any way. The address holds the ID, and never a title or a text. The title is the first message, cut to 60 characters, until the person renames the conversation. A rename keeps the messages. The page sends one write at a time with the revision that it read. After a stale one it saves nothing until the person loads the conversation again. A refused save shows a notice, and the messages stay on the page. The browser stores no part of a conversation. With `chat.keep_history` off the page has no list and sends no write. The page shows no title. A screen reader still gets one. The button in the message box names the model that gets the next message. While the engine reads a long prompt, the place of the reply shows how much of it is read. The number is the engine's own. The page asks for it only when the instance says that its engine takes the field (`reports_prompt_progress`), and an engine that reports nothing leaves the plain waiting line. A screen reader hears the percentage every 5 seconds. A conversation can have instructions, a temperature and a longest reply. The **Thinking** switch of the message box shows only when the instance says that its model can answer without thinking (`thinking_switch`, D103). With the switch off, the page sends `reasoning_effort: "none"`. The page sends the instructions as the first message with the role `system`, and leaves out each value that is not set. A save without `settings` keeps the stored ones.

**A model that loads.** A message sent while a model loads waits in the message box, and the place of the reply shows the state of that load. The page sends the message once, when the instance is ready. **Stop** ends the wait, and no message is sent. It cancels a load only when this page started the load and the load waits behind the running model (section 6.2). The **Models** page cancels any other load. A load that has started goes on in the daemon. The line above the box says so, and says where to stop it. When the page is left, a new conversation starts, or the conversation is loaded again, the wait ends, the load goes on, and the message is not sent. A wait that ends unsent keeps its text: a plain message stays in the box, and the text of a waiting edit moves into the draft.

**A model that is not loaded.** The list of the Chat page holds every model that an engine can load. It reads the models, the fit, the engines, the downloads and the conversions only while the list is open. While nothing is loaded, the page also reads the models and the fit, the engines, the downloads and the conversions that the default of a send needs. A model that the list shows as off is never the default. While one of those reads is out or has failed, there is no default. A message to a model that is not loaded starts its load through the start route of the fleet, with `replace` when another model is loaded, and with no launch settings, so the saved ones apply. A choice starts no load: only a send does. The page does not use load on demand, because that setting is for clients of the gateway. The line above the box says what a send does, and which loaded model it unloads first. A model that does not fit, or whose engine is not ready, cannot be chosen. A pinned model asks before it is unloaded. A conversation that is opened again does not start a load without a choice.

**Device report.** `POST /api/v1/bench/report` writes a device report in Markdown: the device, the
GPU, the memory by its kind (D1450), the driver, the system, Spork, the engines that work, the
finished benchmarks that the owner picks (at most 10), and the Doctor findings that are not OK.
A result that was measured on another machine, or with another system or memory, is marked in the
table (D1451-2).
The Bench page shows it with a copy button and a link to the device report form on GitHub, and
`spork report` prints it. Spork never sends it. The link fills the fields of the form through the
query of its address while the address stays under 6,000 bytes, and else only the short fields.
Opening the link makes the browser send that query to GitHub, so the report text goes to GitHub
when the owner opens the link, before any submit.
The report copies facts from an allow-list only. It copies no ID, path, served name, firmware
version, or Doctor evidence other than the age of kept GPU facts. A Doctor finding gives its summary,
without the names of programs and adapters (D1451). When its GPU facts come from an earlier read, it
also gives their age (D1715). It withholds a whole value that looks like a path, an address, a shell variable,
or a key (D1515), or holds the user name, the full name, the host name, its short form, the rest of
a dotted host name when that rest has a dot itself, the domain part of a Windows user name, or the
name of the home folder.
The kernel, the driver version and the engine version are the exception: Spork checks each against its own strict form first, and shows a value that has that form and holds no private word. Any other value of these fields goes through the general rule (D1451).
The load time comes from the fleet while the fleet still lists the instance of a result.
A report that withholds a value says what the mark means.

## 9. Build, test and release

- Go 1.26, `CGO_ENABLED=0` for release builds, targets `windows/arm64`,
  `linux/amd64` and `linux/arm64`.
  All packages also compile on Linux so CI can test them.
  Windows-only code lives in `_windows.go` files with stubs.
- The workbench builds with Vite into `internal/webui/dist`, which the Go build embeds.
  A placeholder is committed so the Go build works without Node.
- CI is GitHub Actions. The `PR` workflow runs on every pull request to `main` that is
  not a draft: web typecheck, lint, test and build; Go vet, lint and race tests on Linux,
  a cross-vet for `windows/arm64`; Go build, vet and race tests on a hosted Linux on Arm64
  runner; Go build and tests on a hosted Windows on Arm64 runner;
  the site; the lint of the workflows and the dependency audits. A pull request merges
  when the `Required checks` job of `PR` and the `Private terms` scan pass.
- Varroa can also build a commit from the `Jenkinsfile`. It runs the same checks through
  `tools/ci.sh` and builds `spork.exe`. Its result does not gate a merge.
- Windows-only behaviour is tested on a real RTX Spark with `tools/preflight.ps1` before
  a pull request that changes it is merged.
- A change of a Linux reading is tested on a Linux x86-64 machine with an RTX GPU, with
  `tools/preflight.sh`.
- Tests never touch a real engine, the real home directory, or a real power setting.
  The fake engine and temporary directories stand in.
- release-please cuts each release from the Conventional Commits on `main`. The `Release`
  workflow builds the three archives, `SHA256SUMS`, the software bill of materials and the
  winget manifest, and attests their build provenance. The signed manifest that the
  self-update reads (`release.json` and its signature) comes with the self-update.
  [releasing.md](releasing.md) has the steps.

## 10. Decision log

Each decision is one file in [decisions/](decisions/README.md). A number such as D104 in
this document, in another document, or in a code comment names the file that starts with
that number: `decisions/0104-*.md`.

Add a file for every decision that a future contributor could reasonably question. Do not
edit the decision or the reason of an old file; supersede it with a new one.
[decisions/README.md](decisions/README.md) says how to number and write the file.
