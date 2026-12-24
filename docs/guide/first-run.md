# First run

This page shows you how to start Spork, open the workbench, set up Spork, run Doctor, try demo
mode, and stop Spork.

## Start Spork

Spork is a daemon: a program that runs in the background. The `spork` command and the workbench
talk to it.

1. Open a terminal and run:

   ```
   spork start
   ```

   Spork starts in the background and prints its address, such as
   `Spork is running at http://127.0.0.1:8765.` It keeps running after you close the terminal.

2. Check that it runs:

   ```
   spork status
   ```

   The output shows the address of the workbench, the address of the gateway, the version, the
   uptime, and the home folder.

To run Spork in the terminal instead, with its log on the screen, run `spork serve`. Press Ctrl+C
to stop it.

## Open the workbench and sign in

1. Run:

   ```
   spork open
   ```

   Spork asks the daemon for a one-time sign-in code, and opens your default browser at the
   workbench with that code. The workbench trades the code for a session, and you are signed in.
   If Spork is not running, `spork open` starts it first.

2. If no browser opens, the command prints an address instead. Open it in your browser within
   60 seconds. The address works once.

Your browser keeps the keys of the workbench session for the address
`http://127.0.0.1:8765`, not a token. A session ends 30 days after its last use, and at the latest 90 days
after you signed in. To sign in again, run `spork open` again.

The workbench has no password while you use it on the machine that runs Spork. A password is for
sign-in from another device only. See [Security model](../security.md#sign-in-and-the-admin-token).

To open the workbench from another device, see [Use the workbench from another device](network.md).

## Set up Spork

The **Setup** page takes you from a new install to a first reply. It runs each step in place, one
step at a time.

| Step | What you do |
|---|---|
| **Install an engine** | Select **Check for Basalt releases**, then select **Install Basalt**. |
| **Choose a models folder** | Type the full path of an existing folder, then select **Save folder**. |
| **Download a model** | Select the **Download** button of the first model, or open the **Discover** tab of the **Models** page. |
| **Load the model** | Select the **Load** button. |
| **Get a first reply** | Select **Send**. |
| **Connect a tool** | Run `spork launch claude-code`, or open **Integrations**. Then select **Finish**. |

- The top of the page shows the grade of Doctor. Setup changes no system setting.
- To skip a step, select **Skip this step**. To go back to it, select **Do this step**.
- Spork saves your skipped steps, your first reply, and **Finish**. A reload, a restart, or
  another device shows the same state.
- An install, a download, and a load go on when you leave the page.

### Start setup from the home page

On a new machine, **Home** shows **Set up Spork** above **Get started**. A new machine has no
working engine, or no model that a working engine serves.

- Select **Start setup** to open the **Setup** page.
- Select **Not now** to hide the invite on every device.
- After you select **Finish**, the invite does not show again.
- In demo mode, the invite shows until you select **Not now** or **Finish**.

### Run setup again

Open **Settings**, then select **Run setup**.

## Download a model from the terminal

From version 0.8.0, you can list and download models without the workbench.

1. Set the main models folder, then restart Spork:

   ```
   spork config set models.dir <folder>
   spork restart
   ```

2. Choose a model and download it: `spork pull`
3. See the installed models: `spork models list`
4. Load one: `spork load <model>`

A load needs an engine. See [Engines](engines.md).

## Follow the get started steps

The **Home** page shows **Get started** until an engine works and a model is on the machine. Each
step shows its state as **Done**, **Next**, or **Later**. Only the next step has a link.

1. **Install an engine.** Open the **Engines** tab of the **Models** page, then install Basalt, the recommended engine.
2. **Choose a folder for models.** Open **Models**, then set **Main folder**.
3. **Download a model.** Open the **Discover** tab of the **Models** page, then select **Download** on a model.
4. **Load a model.** Open **Models**, then select **Load**.
5. **Connect a client.** Open **Integrations**, then set up a tool.

The list leaves **Home** when an engine works and a model is on the machine. After that, load a
model on **Models**, and set up a client on **Integrations**.

## Read the home page

| Part | What it shows |
|---|---|
| **Now serving** | The loaded model, its engine, its context length, the time since the load, and the GPU memory in use on the machine. |
| **Today** | The requests, the output tokens, the cache hits, and the reply speed since midnight in the time zone of your browser. |
| **Usage** | The output tokens for each day and the usage by model, for 7, 30, or 90 days. |
| **Connect a tool** | The address of the gateway. |
| **Doctor** | The grade of the last run and the number of findings that need a look. |
| **Machine readings** | The memory, the GPU, the CPU, the disks, and the power source. Select it to open it. |

- Token counts come from the engine. A streamed reply without token counts adds a request and no tokens.
- To see each request, select **Open the request log**.
- To delete the request log and the usage history, select **Clear usage** on that page.

## Run Doctor

Doctor inspects the machine and Spork, and gives a grade. It changes nothing.

1. Open the **Doctor** page of the workbench, or run:

   ```
   spork doctor
   ```

   The command works also when Spork is stopped.

2. Read the grade:

   - **A**: every finding is `ok` or `info`.
   - **B**: one or two findings are `warn`, and none is `fail`.
   - **C**: at least one finding is `fail`, or at least three are `warn`.

3. Read each finding that is `warn` or `fail`. A finding has a status, a summary of one line, an
   explanation that says why it matters and what to do, and the evidence that the check read. Many
   findings name a field note, such as FN-07, which you can look up in
   [the field notes](../field-notes.md).

To run one check, pass its ID, for example `spork doctor --check memory.pagefile` on Windows. `spork doctor --json` prints
the report for a script.

[Troubleshooting](../troubleshooting.md#doctor-reports-a-problem) explains the common findings.

## Try demo mode

Demo mode shows invented data with a pretend engine and pretend models, in a temporary home folder. It does not read or change your settings, and it does not touch a Spork daemon that runs. Nothing runs on the GPU.

1. Run `spork serve --demo`. Spork opens the workbench in your browser, signed in.
2. Load a pretend model on the **Models** page, and talk to it on the **Chat** page.
3. Press Ctrl+C in the terminal to end the demo. Spork removes the temporary folder. If a demo ends
   another way, such as when its terminal closes, the next demo removes its folder.

## Stop Spork

Run:

```
spork stop
```

A loaded model keeps running after `spork stop`, and the next start of Spork takes it over. To
unload every model too, run `spork stop --engines`.

If the gateway is sending replies, Spork takes no new request and waits up to 2 minutes for them to
end. `--wait` changes that time, and `--now` cuts the replies at once.

Do not let the laptop sleep while a model is loaded. See
[Troubleshooting](../troubleshooting.md#the-laptop-crashed-while-it-slept).
