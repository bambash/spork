# Security model

This page explains what Spork exposes on your machine and network, what secrets it keeps and how,
and what it sends out of the machine.

[SECURITY.md](../SECURITY.md) is the policy: how to report a vulnerability and what is in scope.
[Design section 7](design.md#7-security-and-privacy) has the full threat model.

## What listens where

| Listener | Default address | Who can reach it | Settings |
|---|---|---|---|
| The workbench and the control API | `127.0.0.1:8765` | Programs on this machine. In network mode, other devices over HTTPS. | `control.host`, `control.port`, `control.lan` |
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

The network traffic of each listener differs:

- The workbench and the control API use HTTPS on the network. The gateway on the network uses plain HTTP, so a gateway key, the prompts, and the replies cross the network in the clear.
- The control port answers plain HTTP only to this machine. A page load over plain HTTP from another device goes to the `https://` address of the same port.
- Spork refuses every other plain request from another device with `https_required`, but that request has already crossed the network. Never type the password on an `http://` address.
- If Spork cannot make or read its certificate, the workbench still listens on the network, and it refuses other devices with `https_required`. This machine still reaches the workbench.

Use the network mode only on a network that you trust. Spork changes no firewall rule: Windows decides whether another device reaches the port.

### Further addresses

The setting `network.addresses` names up to 8 further private IPv4 addresses at which other devices
reach this machine. Use it for an address that forwards to this machine, such as the address of
Windows in front of WSL2.

- Spork checks no ownership of an address. Name only an address that forwards to this machine.
- The `Host` check, the `Origin` check, and the workbench certificate accept each such address. Only
  the listeners on the network use them.
- A request under such an address never counts as a request of this machine, also from a loopback
  address. Its workbench traffic needs HTTPS on the control port.
- Under a forwarded port, the log may show one sender address for every device, because the
  forwarding side connects to Spork.

## The certificate of the workbench

Spork makes a certificate authority of its own, called the certificate authority of Spork (the
authority in this page). The authority signs the workbench certificate, which the workbench sends
to other devices on the network.

The ranges are `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `169.254.0.0/16`,
and `127.0.0.0/8`. All of them are IPv4 ranges. The authority covers no other address.

| Question | Answer |
|---|---|
| Who makes it | Spork. It makes the authority once. It makes the workbench certificate again when the machine has a new address, when `network.addresses` has a new address, and 30 days before the certificate ends. |
| Where | `run\ca.pem` and `run\ca.key` hold the authority. `run\workbench.pem` and `run\workbench.key` hold the workbench certificate. Only your account can read the `run` folder. |
| What the workbench certificate names | `127.0.0.1`, the IPv4 addresses of the machine in these ranges, and the addresses in `network.addresses`. It names no host name. |
| What the authority can sign | Server certificates for IPv4 addresses in these ranges. Its certificate bars IPv6 addresses and host names. |
| What a device that trusts the authority accepts | Any certificate that this authority signs for an address in these ranges. |
| What it does not prove | That the program is Spork. A copy of the `run` folder gives the same proof. |
| When the authority is replaced | When one of its two files is missing, a file cannot be read, the key does not match the certificate, the certificate lacks its limits, or the certificate is not yet valid or ends within 397 days. The workbench then shows a notice, and each device must trust the new authority. |

Anybody who holds `run\ca.key` can sign such a certificate.

Installing the authority makes the device accept server certificates that the authority signs.
The authority certificate limits it to the ranges above and to server authentication.

A device that ignores these limits would accept a certificate for any site from whoever holds the
key. So the key must stay private in every case.

It is `run\ca.key` on this machine, and only your account can read it.

Not every device enforces these limits. Spork has not been tested with every browser and device.

### What HTTPS protects

For a device that trusts the workbench certificate:

- HTTPS protects the password, the session tokens, and the control API traffic, which carries
  what the workbench shows and sends. Someone on the network path cannot read or change them.

HTTPS does not protect:

- The gateway. Its traffic on the network is plain HTTP.
- A device that accepts the browser warning without comparing the fingerprint of the workbench
  certificate.
- A device that is itself compromised.
- A copy of the `run` folder. See [If the `run` folder was copied](#if-the-run-folder-was-copied).

## Sign-in and the admin token

The control API takes one kind of credential: a bearer token in the `Authorization` header. Spork
reads no token from an address or a cookie.

- **The admin token.** Spork writes it to `run\admin.token` in its home folder at its first start.
  The `spork` command reads it there. Only your account can read the `run` folder.
- **Workbench sessions.** `spork open` asks for a one-time code with the admin token, and opens the
  browser with the code in the address fragment. Then:
  - The fragment reaches no server log.
  - The code works once, for 60 seconds.
  - The workbench trades it for a session token. The workbench turns the token into two keys
    that the browser keeps without export, and drops the token. The storage of the address holds
    only the public ID of the session.
  - A credential of the session works for one run of Spork. A restart of Spork ends the credential,
    and the workbench asks for a new one without a sign-in.
  - Sessions end after 30 days without use, and at the latest after 90 days.
- **The workbench password.** It lets a device on the network sign in.
  - Spork allows at most 5 wrong passwords a minute, for all callers together.
  - A session that signs in over HTTPS can do everything that a session on the machine can do. That includes:
    - Install, cancel, or remove an engine, and change the engine repositories and folders.
    - Change a setting of Windows through a Doctor fix.
    - Set up, test, or undo the settings file of a coding agent.
    - Create and revoke gateway keys.
    - Change the workbench address, the gateway address, and the workbench password.
  - Spork keeps at most 8 sessions from other devices. A new one ends the least recently used of them.
  - Setting or clearing the password ends every session of another device.
  - A device signs out with **Sign out** in the workbench. That ends its session.
  - A device that signs in sees the folder paths that the workbench shows.

Treat the workbench password as control of Spork on this machine.

Before the `spork` command sends the admin token on a connection, it asks the server to prove that
it knows the token. A program that took the port of a stopped Spork cannot pass that proof, so it
never sees the token.

The workbench makes a weaker form of the same check. It asks for the proof before it sends its
credential. On a machine that other people use, open the workbench with `spork open`, which makes
the full check.

## Secrets and how Spork keeps them

| Secret | Where | In what form |
|---|---|---|
| Admin token | `run\admin.token` | The token. Only your account can read it. |
| Workbench sessions | `run\sessions.json` | Digests of the session tokens. A digest can make a credential, so the file is as secret as the admin token. |
| Certificate authority key | `run\ca.key` | The key in PEM. Only your account can read it. Spork never shows it or sends it. |
| Workbench certificate key | `run\workbench.key` | The key in PEM. Only your account can read it. Spork never shows it or sends it. |
| Workbench password | `run\password.json` | A PBKDF2-HMAC-SHA-256 hash with a random 16-byte salt and 600,000 iterations. |
| Gateway API keys | `state\keys.json` | A salted SHA-256 hash of each key. Spork shows a key once, when it creates it. |
| Engine keys | `run\instances\<id>\` | A file that only your account can read. An engine gets its key from a file or the environment, never from its command line. |
| Hugging Face token | Not kept by Spork. | Spork reads it at each request from `HF_TOKEN`, `HUGGING_FACE_HUB_TOKEN`, or the token file of the Hugging Face tools. |
| The key of the Claude Code setup | `%USERPROFILE%\.claude\settings.json` | The key in plain text, in the settings file of Claude Code. Undo revokes it. |

A secret never shows in a command line, a log, an error, an API answer, or the workbench after its
creation.

## Who can change the home folder

Spork runs engines and tools from its home folder. At each start, Spork checks who can change the home folder, `engines`, and `tools`.

| What Spork finds | What Spork does |
|---|---|
| Another account owns the folder, or can change files in it | Spork does not start. The error code is `home_open`. `spork doctor` shows a failure. |
| Another account can read files in the folder | Spork starts. `spork doctor` shows a warning. |
| Spork cannot read who has access to the folder | Spork starts. `spork doctor` shows a warning. |
| Only your account, SYSTEM, and Administrators have access | Spork starts. |

- On Linux, the folder is open when a user other than you or `root` owns it, or when its mode has a group or other write bit.
- The `run` folder holds the secrets. It admits your account, SYSTEM, and Administrators only, wherever the home folder is.
- A home folder that Spork creates passes the check. Spork never changes the access rules of a folder that you made, unless you confirm the fix below.
- To fix a refused home, run `spork doctor --fix home-private`, or set `SPORK_HOME` to a folder that does not exist yet and install the engines again.

### The fix for an open home

- The fix changes the home folder only. On Windows, your account, SYSTEM, and Administrators keep access, and files that inherit their access follow. On Linux, the mode becomes `0700`.
- The fix refuses a link, a folder that another account owns, a volume that keeps no access rights, and a folder that holds files of another program.
- Spork records the old access rights in `state\doctor-journal.json`. `spork doctor --undo home-private` puts them back, and Spork does not start from a home that other accounts can change.
- On Windows, the undo takes inherited rights from the parent folder as it is at that time.
- Spork cannot tell whether another account changed a file before the fix. If you do not trust the other accounts, install the engines again.

## What Spork sends out of the machine

Spork goes online by itself for two things only: the daily check for new engine releases, and the
daily check for a new release of Spork. Every other request follows something that you asked for.

| Traffic | To | When | How to turn it off |
|---|---|---|---|
| The release list of each engine that Spork can install | `api.github.com`, or the host of the repository that you set for the engine | About 2 minutes after Spork starts, then once a day. Also when you select **Check for updates** on the **Engines** tab of the **Models** page. A list younger than a day comes from the cache. | `spork config set updates.check false`, or the **Updates** part of the **Settings** page. The button on the **Engines** tab still works. |
| The release list of Spork | `api.github.com`, for the repository `bambash/spork` | About 2 minutes after Spork starts, then once a day. Only a release build asks, and a build from source does not. A list younger than a day comes from the cache. | `spork config set updates.check false`, or the **Updates** part of the **Settings** page. |
| Hugging Face search, repos, and model cards | `huggingface.co` | When you search or open a repo on the **Discover** tab of the **Models** page, or open an address that names a repo. | Do not search, and do not open an address that names a repo. |
| Hugging Face downloads | `huggingface.co`, and the file-storage hosts that it redirects a download to | When you download. A download that was running or waiting when Spork stopped goes on when Spork starts again. | Pause or cancel the download in the **Downloads** list. |
| The archive of an engine release | The release pages of the repository of the engine on `github.com`, or the host of the repository that you set | When you install or update an engine. | Do not install. |
| The release of one tag of llama.cpp, for its checksum | The release API of the repository of the upstream build, `api.github.com`, or the host of the repository that you set | When you install or update the upstream build of llama.cpp. | Do not install. |
| The CUDA runtime archive of the upstream build of llama.cpp | The release pages of `ggml-org/llama.cpp` on `github.com`, or the host of the repository that you set | When you install the upstream build of llama.cpp. The archive is the second download of the install. | Do not install. |
| The pinned `uv` program | `github.com/astral-sh` | During the first install of Basalt, and when the kept copy fails its check. | Do not install. |
| The cuBLAS libraries of Basalt | On Windows, `developer.download.nvidia.com`. On Linux, `files.pythonhosted.org`. | During an install of Basalt, only when the machine has no copy that Spork can use. | Do not install. On Linux, you can also set `engines.cublas_dir`. |
| Python and the Python packages of an engine | The addresses that the lock file of the release names | During an install of Basalt, when `uv` makes the Python environment. | Do not install. |
| Python and the Python packages of the vLLM port | `pypi.nvidia.com`, `pypi.org`, and `files.pythonhosted.org`. `uv` gets its managed Python from `github.com`. | During an install of the vLLM port, when `uv` makes its Python environment. | Do not install. |

On Linux, Spork downloads the wheel `nvidia-cublas` 13.11.0.59 of NVIDIA from PyPI, only in an install
of Basalt that you start. Spork checks it this way:

- Spork downloads from the one address that it pins for your platform, over `https`. The download client follows an `https` redirect to another host, and the SHA-256 of the file decides whether Spork keeps it.
- Spork refuses the download when its size or its SHA-256 differs from the pin, before it unpacks anything.
- Spork unpacks only the two libraries and the licence file, each under a name that Spork gives. It refuses an
  entry that is a link or that leaves the folder.
- Spork puts the files into the folder `spork-cublas` of the copy. A start uses that folder only when the folder
  and its files belong to you or to `root`, and no other account can write to them.

The folder of `engines.cublas_dir` is the same kind of folder. Spork refuses it when another account can change
it. Spork never uses the variable `LD_LIBRARY_PATH` that you set for other programs.

Each request that Spork itself sends has the `User-Agent` header `spork/<version>`, and nothing
about the machine or about you. The requests for Python and its packages come from `uv`, with the
header of `uv`. Spork sends your Hugging Face token only to the host of the Hub, never to a
host that a download redirects to.

Spork sends nothing else. It sends no telemetry, no crash report, and no identifier.

It never sends a prompt, a reply, or the content of your files to anybody. Spork does not look for new releases of
itself, and it does not fetch a newer catalog.

## Conversations that Spork keeps

Spork keeps each conversation that a client saves through `/api/v1/chats`. This table lists what Spork keeps.

| Question | Answer |
|---|---|
| What | The title, the instructions and the other settings, the messages, the replies, the thinking, and the model name of each saved conversation. Not the requests of gateway clients. |
| Where | `history\chats\` in the home folder, one file for each conversation. Only your account, SYSTEM, and Administrators can read a file. |
| Who sees them | Every workbench session, also one from another device. The holder of the admin token can read them too. |
| How long | Until you delete them. At most 500. Then Spork refuses a new one. |
| How to stop | `spork config set chat.keep_history false`. This deletes nothing. |
| How to delete | `DELETE /api/v1/chats`, or stop Spork and delete the files in `history\chats\`. |

## What Spork logs

- **The daemon log**, `logs\daemon.log`: one line for each gateway request with the method, the
  path, the instance, the status, the time, the size of the answer, and the ID of the key. It holds no header, no query, no body, no prompt, and no reply. The log is rotated at `logs.max_size_mb`.
- **The engine logs**: what each engine prints, which is up to the engine. Spork masks the engine key in the lines that it
  shows. The gateway passes only the query name `beta` to an engine, so no other part of a request's query reaches an engine or its log.
- **The usage history**, in `history\`: for each hour, model, and API key, the number of requests, tokens, and timings. It holds the ID of a key, which is random, and never its name or its value. `history.enabled` turns the history off, and the **Usage** page, which **Home** links to, clears it.

`spork doctor` and its JSON form show folder paths. Read them before you share them.

## How Spork checks downloads

- **Engines.** Spork checks each release in these steps:
  - Spork reads the manifest of the release before it downloads the archive.
  - A Basalt release from its default repository must carry a valid signature of the key that is
    built into Spork.
  - Spork then checks the size and the SHA-256 of the archive before it unpacks anything.
  - It unpacks under limits of size and number of files, and checks the layout before anything runs.
  - The vLLM port has no signature. Spork checks these:
    - The SHA-256 digest of the archive and of the wheel, from the release API.
    - The wheel inside the archive, against the digest of the wheel asset.
    - The three requirement files, before any `uv` command runs. A line that Spork does not accept
      stops the install.
  - One wheel comes from `github.com` by a direct link. Its requirement line holds its SHA-256.
  - The vLLM environment pins each package by version, not by hash. A package that the requirement
    files do not list resolves when the install runs.
  - `uv` checks each file against the hash that its index gives. That check does not show a file
    that someone replaced at the index.
- **Unverified repositories.** A release that Spork cannot verify has only a checksum from the same
  release. Then:
  - That proves that the download is complete.
  - It does not prove who published it.
  - For the upstream build of llama.cpp, the **Engines** tab of the **Models** page says that the checksum comes from
    GitHub, not from the publisher. That proves the download is complete, but not who built the files.
  - For the Unsloth build of llama.cpp, the **Engines** tab says that the checksum comes from the
    publisher's manifest in the same release. That proves the download is complete. It does not
    prove who published the files.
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

## If the `run` folder was copied

A copy of the `run` folder holds the key of the authority, the key of the workbench certificate, the
admin token, the hash of the workbench password, and the keys of the engines. Use these steps when the folder may have been
copied or taken with the laptop. They apply to the workbench on the network.

1. Stop Spork. Run `spork stop`.
2. In the `run` folder, delete `ca.pem`, `ca.key`, `workbench.pem`, `workbench.key`, and
   `admin.token`.
3. Run `spork start`. Spork makes a new authority, a new workbench certificate, and a new admin
   token. Every session ends.
4. On each device that trusted the old authority, remove the old authority. Then install the new
   one. Run `spork cert export spork-ca.crt`, and see
   [Use the workbench from another device](guide/network.md#install-the-authority).
5. Set a new workbench password. Run `spork password set`.

## What Spork does not defend against

- Software that already runs as your user. It can read the files that Spork can read.
- A device that accepts the browser warning without comparing the fingerprint of the workbench
  certificate. Anybody on the network path can then show their own certificate, and read the
  password and the session.
- Anybody who can watch the network while the gateway listens on it. Gateway keys, prompts, and
  replies are not encrypted.
- Anybody who copies the `run` folder. They can show a certificate that a device which trusts the
  authority accepts, for an address in the ranges above. They also hold the admin token.
- Another user of the machine who takes the port of Spork while Spork is stopped, when your
  browser then loads the workbench address. The page of that user cannot take the session out of
  your browser, because a credential works for one run of Spork and the key cannot be read. A page
  of that user that is still in the browser when Spork is back can act with the session.
  - To end the session, select **Sign out** in the workbench.
  - Close the workbench tabs.
  - Clear the site data of the address.
  - If you cannot sign out, stop Spork and delete `run\sessions.json`. Every browser then signs in
    once more.
- A proxy or a tunnel in front of the workbench counts every request under `127.0.0.1` as a request of
  this machine. A request under a further address never does. Do not put one in front of the
  workbench, including a port on Windows that forwards to `127.0.0.1` of a WSL2 machine.

## Report a problem

Do not open a public issue for a vulnerability. [SECURITY.md](../SECURITY.md) says how to report it
in private.
