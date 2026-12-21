# Troubleshooting

This page lists common problems by symptom, with the likely cause and what to do.

An error of Spork ends with a code in brackets, such as `[port_in_use]`. Search this page for the
code.

When nothing here helps, [open an issue](https://github.com/bambash/spork/issues/new/choose)
with the output of `spork version` and `spork doctor`. Read it first, and replace each private path,
user name and host name.

## Doctor reports a problem

Run `spork doctor`, or open the **Doctor** page. Each finding explains itself. These are the common
ones.

| Check | Finding | What to do |
|---|---|---|
| `driver.version` | The driver is older than the branch R616. | Install the newest driver for your device from the NVIDIA app or from the maker of the device, then restart Windows. CUDA does not work on Windows on Arm with an older driver. |
| `memory.pagefile` | The page file starts smaller than the GPU share, or Windows chooses its size. | Set the page file. See the steps under the table. |
| `memory.headroom` | Windows cannot commit more memory now. | Close programs that use much memory before you load a model. Check the page file. |
| `memory.share` | Information: the share of the GPU, and what Windows sees. | A larger share holds larger models and leaves Windows less RAM. Change it in the tool of the maker of the device or in the NVIDIA app, then restart. |
| `env.wsl` | The memory limit of WSL leaves Windows little RAM. | Set `memory` in the `[wsl2]` section of `.wslconfig` in your user folder, then run `wsl --shutdown`. |
| `runtime.vcredist` | The Visual C++ runtime for Arm64 is not installed. | Install it from Microsoft, at the address that the finding names, and run Doctor again. |
| `ports-free` | Another program holds a port of Spork. | See [The port is in use](#the-port-is-in-use). |
| `env.ports` | Information: other programs hold watched ports. | Nothing, unless Spork cannot start. |
| `storage.space` | A disk of Spork has little free space. | Free space, or choose a models folder on another disk. |
| `home-writable` | Spork cannot write to its home folder. | Check the access rights of the folder, or set `SPORK_HOME` to a folder that you can write to. |
| `device.wifi` | A network adapter reports a problem. | Restart Windows. On the reference machine the Wi-Fi adapter can stop after many standby cycles. |
| `machine.identity` | Information: the machine is not an RTX Spark. | Nothing. The checks for an RTX Spark are skipped. |

To set the page file, follow these steps:

1. Run `sysdm.cpl`. Choose **Advanced**, **Settings** under **Performance**, **Advanced**, then **Change** under **Virtual memory**.
2. Clear **Automatically manage paging file size for all drives**, choose the system drive, choose **Custom size**, and set the initial and the maximum size to at least the size that the finding names.
3. Choose **Set** and **OK**, then restart Windows.

A finding about the WebView2 runtime does not matter while you use the workbench in a browser.

## The laptop crashed while it slept

**Cause.** An RTX Spark laptop can crash when it enters Modern Standby with a model in memory.

- On the reference machine, Windows logged bugcheck `0x19C` and Kernel-Power event 41.
- On battery, the trigger was the idle sleep timeout.
- Closing the lid and pressing the power button also put the laptop to sleep.
- The sleep guard of Spork is not built yet. See field notes FN-01 and FN-03.

**What to do.** Do not let the laptop sleep while a model is loaded.

- Unload every model before you close the lid or leave the laptop: select **Unload** on the Serve
  page, or run `spork stop --engines`. `spork stop` alone keeps the models loaded.
- While you serve, set the sleep timeouts in **Settings > System > Power & battery** so that Windows
  does not sleep on idle.

## The screen saver does not start while a model is loaded

**Cause.** An engine can hold the display on while it serves. A power request that requires the
display stops a blank screen saver from starting.

Spork cannot release a request that an engine
holds itself. See field note FN-20.

**What to do.** You can tell Windows to ignore the display request of one program:

1. Open a terminal as administrator.
2. Run `powercfg /requests`. Under `DISPLAY`, find the program that holds the request.
3. Run this command, with the name of that program:

   ```
   powercfg /requestsoverride PROCESS <program>.exe DISPLAY
   ```

To remove the override, run `powercfg /requestsoverride PROCESS <program>.exe` in an administrator
terminal. Spork does not set this for you.

## The model does not load

The **Serve** page shows why a load failed, with the last lines of the engine log. The class of the
failure says where to look:

| Class | Likely cause | What to do |
|---|---|---|
| `out_of_memory` | The model and its context do not fit in the GPU share, or Windows has too little free RAM or commit. | Close programs that use much RAM. Check `memory.pagefile` in Doctor. Load the model with a shorter context, or choose a smaller variant. |
| `missing_library` | A library that the engine needs is not beside its program. | Run Doctor. For llama.cpp, copy the CUDA runtime libraries next to `llama-server.exe`. For Basalt, install another version on the **Engines** page. The install puts `cublas64_13.dll` and `cublasLt64_13.dll` beside the program of the new copy. For a copy that Spork did not install, copy the two files beside its program yourself. |
| `refused_setting` | The engine refused a launch setting. | Open the launch settings of the model on the **Serve** page, and remove the setting that the log names. |
| `port_in_use` | Another program holds a port of the engine range. | Close that program, or move the range with `engines.port_min` and `engines.port_max`. |
| `crash` | The engine ended by itself. | Read the engine log on the **Serve** page. Run Doctor. |

Other answers:

- **`no_free_port`**: every port of the engine range is taken. Unload a model, or widen the range.
- **`ready_timeout`**: the engine was not ready in time. A large model can take long to load.
  Try again, and read the engine log.
- **`model_load_failed`** from the gateway: a load on demand failed. The workbench shows why.
  - While nothing changes, Spork answers this at once for 15 minutes and does not try again.
  - Load the model on the **Serve** page: a load that a person starts always tries.
- **`model_not_on_demand`** from the gateway: the model belongs to an engine that does not load on
  demand. Load it on the **Serve** page, or add its engine under **Load on demand**. That control is in **Gateway and network settings** on the **Settings** page, so open that section first.
- **`key_scope`** from the gateway: the key has the scope `inference` and cannot start a load. Load
  the model first, or use a key with the scope `inference+models`.

## A model is missing from the list

Spork leaves out a GGUF model that it cannot serve. The daemon log, `logs\daemon.log` in the home
folder, says why. Every warning gives `path`, the file that Spork read.

| Warning | Cause | Log attributes | What to do |
|---|---|---|---|
| `a file of a split GGUF set is missing, so the model is left out` | A model in several files has a missing file, or fewer or more files than its set states. | `files` and `found` when the number differs. `file`, `files` and `name` for a missing file. | Download the missing file into the same folder. The model appears when you open the **Models** page again. |
| `a file of a split GGUF set cannot be read, so the model is left out` | A file of the set is present, but Spork cannot read it. | `file`, `files`, `name` and `error`. The `error` gives the reason. | Download the file again. The model appears when you open the **Models** page again. |
| `a GGUF file is cut short, so the model is left out` | A file is smaller than its tensor table states. | `file`, `files`, `name`, `disk_bytes` and `stated_bytes`, in bytes. | Let the download finish, or download the file again. The model appears when you open the **Models** page again. |

## A download stops

| Code | Cause | What to do |
|---|---|---|
| `hub_no_models_folder` | No main models folder is set. | Choose it on the **Models** page. |
| `hub_no_space` or `no_space` | The disk of the models folder has too little space. Spork keeps 2 GB free. | Make room, then select **Retry**. The files that arrived stay. |
| `hash_mismatch` | A file did not have the size or the SHA-256 that the Hub states. Spork deleted it. | Select **Retry**. It downloads the deleted file again. |
| `hub_failed`, `hub_offline` | The network or the Hub failed. | Select **Retry** when the network works. The download goes on where it stopped. |
| `hub_gated` | The repo needs an account that accepted its terms. | Accept the terms on the Hugging Face website, and sign in with the Hugging Face command-line tool. |
| `hub_rate_limited` | The Hub asks Spork to wait. | Wait, then try again. |
| `hub_folder_refused` | The folder of the download exists already, or is not one that Spork made. | Retry the download that made the folder, or move the folder away. |

## The port is in use

**Cause.** `spork start`, `spork serve`, or a change of the gateway address in the workbench fails
with `[port_in_use]`. Another program holds the control port (8765) or the gateway port (7775).
`spork doctor` names the setting in the check `ports-free`, and the program in the check `env.ports`.

**What the message says.** The message names the program that holds the port:

- The file name of the program and its process ID, for example `node.exe (process ID 4120)`.
- **Probably by.** The program holds the port on the IPv6 address `[::]`. Windows does not say
  whether that socket also takes IPv4 connections. Spork cannot tell whether the program holds the
  address that you chose.
- **The System process (process ID 4).** Windows holds the port. See the next section.

**What to do.**

- If the message names an older Spork that did not stop, run `spork status`, then `spork stop`.
- If the message names another program, close that program.
- Or move Spork to another port:

  ```
  spork config set gateway.port 7776
  ```

- To try once with ports that the system chooses, run `spork serve --control-port 0 --gateway-port 0`.

**When Windows holds the port.** The message names the System process, or it says that Windows keeps
the port. Windows does not let you stop the System process, so do not try.

1. Run this command in a command prompt to list the port ranges that Windows reserves. It changes
   nothing.

   ```
   netsh interface ipv4 show excludedportrange protocol=tcp
   ```

2. Choose a port that is outside the reserved ranges.
3. Set the port:

   ```
   spork config set gateway.port 7776
   ```

If the error is `[already_running]`, a Spork of the same home folder runs already. Run
`spork status`.

## Spork does not answer

**Cause.** A command ends with exit code 4 and says that Spork does not answer at the moment. The
machine is busy, most often with the load of a model, which can make Windows page for many seconds.

**What to do.** Wait, then run `spork status` again. Spork starts nothing while it waits.

## Spork does not start

- **`[invalid_config]`**: a setting has a problem. Run `spork config show`: the problems follow the
  settings, each with its code. Correct each one with `spork config set`, or in the file that
  `spork config path` names.
- **`[home_not_resolved]`**: `SPORK_HOME` is not a full path, or `LOCALAPPDATA` is not set. Set
  `SPORK_HOME` to a full path.
- **`[home_unwritable]`**: Spork cannot create its folders. Check the access rights, or set
  `SPORK_HOME` to another folder.
- **`[home_unprotected]`**: Spork cannot make its `run` folder private to your account, so other
  accounts might read the admin token. The folder is a link, another account owns it, or its volume
  keeps no access lists, such as a FAT volume. Set `SPORK_HOME` to a folder on an NTFS volume that
  your account owns.
- When `spork start` fails, it prints what the daemon wrote, and the path of the start log,
  `logs\daemon-start.log`. The daemon log is `logs\daemon.log` in the home folder.

## The browser warns about the certificate

**Cause.** The device does not trust the authority yet. This is the case on the first visit from a
device. Other causes:

- The device accepted the warning for an older workbench certificate.
- The address that you open is not one that the certificate names. The certificate names `127.0.0.1`
  and the IPv4 addresses of the laptop in the [ranges of the security model](security.md#the-certificate-of-the-workbench).

**What to do.**

1. Open the workbench by its IP address, such as `https://192.168.1.20:8765/`. A host name gets
   `forbidden_host`.
2. Open the certificate details of the warning page. Compare the SHA-256 fingerprint of the
   certificate with the **Workbench certificate** fingerprint from `spork cert show`. If they differ,
   stop.
3. Install the authority on the device. See
   [Use the workbench from another device](guide/network.md#install-the-authority).

## The workbench answers forbidden_host to another device

**Cause.** The `Host` header names an address that Spork does not hold in network mode. Spork holds
`127.0.0.1` and the IPv4 addresses of the laptop in the ranges of the security model. A host name and
a public IPv4 address are not held.

**What to do.** Open the **Network** address from `spork status`.

## The workbench answers https_required

**Cause.** A device sent a plain HTTP request that is not a page load. Spork answers a page load
over plain HTTP from another device with a redirect to HTTPS. Any other plain request, such as a
sign-in or an API call, gets `https_required`.

This code also appears when the certificate is not ready.

**What to do.** Use `https://` with the same address and port. Spork refuses the plain request, but
it has already crossed the network. Never send a password or a token over plain HTTP.

A script must use HTTPS too, and trust the certificate of the authority:

```
curl --cacert spork-ca.crt https://192.168.1.20:8765/api/v1/ping
```

## A device warns again after an install

**Cause.** The warning returns in one of these cases:

- The device accepted the warning, not the authority. The warning returns when the workbench
  certificate changes.
- Spork made the authority again. It does this when one of its two files is missing, a file cannot
  be read, the key does not match the certificate, the certificate lacks its limits, or the
  certificate is not yet valid or ends within 397 days.

The workbench shows the notice **The certificate authority of Spork is new**. The daemon log has a
warning with the reason.

**What to do.** If the notice appears, run `spork cert export spork-ca.crt`, install the file on the
device, and remove the old authority from the same place. If the `run` folder may have been copied,
see [If the `run` folder was copied](security.md#if-the-run-folder-was-copied).

## A device refuses the certificate after the install

Some devices refuse a certificate even after you install the authority. Check these in order:

1. **The address.** Open the **Network** address from `spork status`. It is an IPv4 address of the
   laptop in one of the ranges that the [security model](security.md#the-certificate-of-the-workbench)
   lists, and the certificate names it. Run `spork cert show` and check the **Addresses** row.
2. **The date and time.** The clock of the device is right. A device with a wrong clock sees the
   certificate as not yet valid, or as ended.
3. **The fingerprint.** If the device shows a fingerprint for the authority, it matches the one under
   **Certificate authority of Spork** in `spork cert show`. Another fingerprint means that you
   installed another file.
4. **The TLS version.** The device supports TLS 1.3. Spork accepts only TLS 1.3. A browser or a
   system without TLS 1.3 cannot connect.

If the device still refuses after these checks, you can accept the warning for this device. Compare
the workbench certificate fingerprint first. Do not continue past the warning when the fingerprints
differ.

## Other devices cannot connect because Spork has no certificate

**Cause.** Spork could not make or read its certificate. The workbench still listens on the network,
but it refuses other devices with `https_required`. This machine still reaches the workbench.

The workbench shows the notice **The workbench cannot use HTTPS on the network**. The daemon log has
the error **the certificate of the workbench could not be made or read**.

**What to do.**

1. Read the error in `logs\daemon.log`.
2. Check that `run\` is a folder that your account owns, and that `run\ca.pem` and `run\ca.key` are
   files, not folders.
3. Run `spork restart`.

## The workbench asks to sign in again

The workbench shows **This browser is not signed in**, **Your session ended**, or **This sign-in link
did not work**. Run `spork open` on the machine that runs Spork. It opens the workbench signed in.

A session ends:

- 30 days after its last use, and at the latest 90 days after you signed in.
- When you sign out.
- When Spork did not stop cleanly the last time, such as after a crash or a power loss.
- When Spork makes a new admin token, such as after you deleted the `run` folder.
- For a device on the network: when somebody sets or clears the workbench password.
- For a device on the network that signed in over plain HTTP: at the first start after the update
  to HTTPS. That device signs in again over `https://`.

The session belongs to the address of the workbench. A browser that opens another address or port,
such as after a change of `control.port`, has no session there. Spork answers a page load at
`localhost` by sending the browser to `127.0.0.1`.

For the `https` address, see [Use the workbench from another device](guide/network.md#sign-in).

A sign-in link works once, and for 60 seconds. If it did not work, run `spork open` again.

## An agent cannot reach the gateway

Check these in order:

1. **Spork runs, and a model is loaded.** Run `spork status`. The gateway answers
   `no_model_running` while no model is loaded.
2. **The address.**
   - OpenAI clients use `http://127.0.0.1:7775/v1`.
   - Anthropic clients, such as Claude Code, use `http://127.0.0.1:7775` without `/v1`.
   - After a change of the gateway address, apply the setup on the **Integrations** page again.
3. **The key.** `invalid_api_key` (401) means that keys exist and the request has none, or a wrong
   or revoked one.
   - Once any key exists, every program needs one.
   - Codex, OpenCode, Pi, and OpenClaw read the key from `SPORK_API_KEY`: set it, or start them with `spork launch`.
4. **The scope.** `key_scope` (403) means that a key with the scope `inference` asked for the model
   list or for a load. Create a key with `--scope inference+models`.
5. **The model name.** `model_not_found` (404) means that no loaded model has the name in the
   `model` field. `GET /v1/models` lists the names.
6. **From another machine.** `forbidden_host` (403) means that the client used a host name: use the
   IP address of the machine. Check that the gateway listens on a network address, that a key
   exists, and that the Windows firewall allows the port.
7. **From a web page.** `forbidden_origin` (403): the gateway takes no request from a web page. Call
   it from a program.
8. **The body.** `unsupported_media_type` (415): send `Content-Type: application/json`.

[The API reference](api.md#errors) lists every error of the gateway.
