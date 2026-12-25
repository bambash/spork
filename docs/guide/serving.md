# Serving

This page explains the gateway: its address, API keys, load on demand, idle unload, a first request,
and use from another machine.

## The gateway

The gateway is the one address through which your programs reach a loaded model. It speaks the
OpenAI API and the Anthropic API. It reads the `model` field of each request and passes the request
to the engine that serves that model.

By default the gateway listens on this machine only, on port 7775:

| API | Base address |
|---|---|
| OpenAI | `http://127.0.0.1:7775/v1` |
| Anthropic | `http://127.0.0.1:7775` (the client adds `/v1/messages`) |

The gateway also answers on `localhost` and `[::1]` with the same port. `spork status` and the **Settings** page show the address. To change the port, use the **Settings** page, or run
`spork config set gateway.port <port>` and restart Spork.

## Load a model

1. Open the **Models** page.
2. In the row of the model, select **Load**. The row shows **Starting**, then **Loaded** when the model is ready.
3. Optional: to change a launch setting, select the settings button of the row, the icon with sliders. The panel under the table shows the settings of the model.
4. Optional: to keep the changes for later loads, select **Save for this model** in **Advanced settings**.
5. Select **Load** in the panel to load the model with the changed settings.

If you change no setting, **Load** in the row sends no settings. Spork then uses the saved settings of the model, the proposal, or the engine defaults, as [Proposed settings](#proposed-settings) explains.

If Spork refuses a setting that you changed, the panel stays open with your changes. **Advanced settings** opens and shows the setting to fix.

To close the panel, select **Close**. You can also press Escape when the focus is on the heading of the panel or on **Close**. Changes that you did not save are dropped.

Spork keeps one model loaded. To load another model, select **Load** on its row: Spork waits for the replies of the loaded model, unloads it, and loads the new one. You can close the page.

To stop the wait, select **Cancel** on the new model's row. Before the unload starts, the first model stays loaded. If the new model does not load, Spork does not load the first model again.

**Cancel** stops only a load that still waits. After Spork starts to unload the first model, the load goes on. When the new model starts to load, its row shows **Unload**.

## Check the memory fit

The **Models** page shows a fit label for each model. The label says whether the model fits this
machine with its launch settings. The check starts no engine.

| Label | Meaning | What to do |
|---|---|---|
| **Fits** | Every memory limit passes. | Select **Load**. |
| **Streams from disk** | Every limit passes, and part of the model is read from the disk while it runs. Replies are slower. | Select **Load**. To keep the model in memory, close other programs or choose a smaller quantization. |
| **Tight** | A limit is close to full, or Spork cannot check a value. The load may fail. | Select the settings button of the model. Follow the next step. |
| **Will not fit** | A limit is over. The load is expected to fail. | Select the settings button of the model. Follow the next step. You can still select **Load**. |

Spork checks five limits: GPU memory, free RAM of Windows, locked RAM, the commit limit of Windows,
and free disk space. The panel of the model shows the limit that binds and one next step. To see the
numbers, select **How Spork checked** in the panel.

- While a model is loaded, Spork uses the memory readings from before that load.
- On an RTX Spark, the label of a Basalt model covers the load. A long conversation needs more memory. When a model reads **Fits** but its whole context does not fit, the panel shows the longest conversation that does.
- A model that reads **Streams from disk** shows that line only when its weights come close to the GPU memory share.

On Linux, Spork leaves out a limit that the system does not have. It checks the commit limit only when the system enforces it.

## API keys

While no API key exists, a program on this machine can use the gateway without a key. Once a key
exists, every request needs a valid key, except the health check.

A program sends the key in one of two headers:

- `Authorization: Bearer <key>`, as OpenAI clients do.
- `x-api-key: <key>`, as Anthropic clients do.

A key has one of two scopes:

| Scope | What it reaches |
|---|---|
| `inference` | The routes that send a request to a loaded model. |
| `inference+models` | The same, the list of models, and a load on demand. |

Most coding agents list the models first. Give them a key with the scope `inference+models`.

To create a key:

```
spork keys create my-agent --scope inference+models
```

The command prints the key once. Copy it then: Spork keeps only a salted hash of it and cannot show
it again. The **Settings** page, under **API keys**, does the same.

To list the keys, with their IDs and their last use:

```
spork keys list
```

To revoke a key, pass its ID. Requests with it are refused at once:

```
spork keys revoke <id>
```

The `keys` commands work whether Spork runs or not.

## Replace the loaded model

Spork keeps one model loaded. To load another one in its place, run `spork load MODEL --replace`.

- Replies that run end first. Spork cuts none.
- New requests for the old model get the error `model_busy`. Requests for the new model wait for it.
- To cancel, press Ctrl+C in the `spork load --replace` that sent it, or run `spork unload MODEL` with the new model. Before the unload starts, the old model stays loaded.
- After the unload starts, Ctrl+C cancels nothing. `spork unload MODEL` still ends the load, and then no model is loaded.
- To skip the wait, unload the old model. That cuts its replies.
- After 30 minutes, Spork gives up and unloads nothing.
- If the new model does not load, Spork does not load the old one again.
- A pinned model needs `--replace-pinned`.

## Load on demand

A request can name a model that is not loaded. When the engine of that model is in the setting
`gateway.on_demand_engines`, the gateway loads it, and the request waits.

By default only Basalt models load on demand. To choose the engines, use **Load on demand** under **Gateway and network settings** on the **Settings** page.

When another model is loaded, Spork swaps the models: it waits up to 30 seconds for the requests in
flight, unloads the loaded model, and loads the requested one. If a reply still runs
then, the request gets the error `model_busy`, and the loaded model stays. A swap never unloads a
pinned model.

Before a swap, Spork checks the [memory fit](#check-the-memory-fit) of the requested model:

- **Will not fit:** The request gets the error `model_load_failed` with the class `model_wont_fit`,
  and the loaded model stays. The message gives the reason and the next step.
- **Any other label, or no label:** The swap goes on.

To load a model with the label **Will not fit** anyway, unload the loaded model on the **Models**
page, and then load the other one.

Some models have a known failure on one kind of GPU memory. For example, a model can answer short prompts and fail on a long one.

- When another model is loaded, a request for such a model gets the error `model_load_failed` with the class `model_known_failure`. The loaded model stays.
- When no model is loaded, the request loads the model.
- To use the model anyway, load it on the **Models** page or with `spork load MODEL --replace`. To keep it loaded, pin it.

While the model loads:

- A streaming request gets keep-alive comments every 5 seconds, and then the reply.
- Another request waits up to 2 minutes. It then gets the error `model_loading` with
  `Retry-After: 10`, and the load goes on.
- If the load fails, a streaming request gets the error `model_load_failed` as its last event.
  Another request gets it with the status 503.

A request for a model of another engine gets the error `model_not_on_demand`. Load that model on the
**Models** page first. A key with the scope `inference` cannot start a load.

## Idle unload and pins

The **Models** page has a section named **When Spork unloads a model**. It is closed until you select it. It holds two rules:

- **Unload when idle** unloads a model when no request has reached it for the time that you set,
  up to one day. It is off until you set it. A request in flight counts as a use.
- **Keep <model> loaded** pins the model. Spork never unloads a pinned model for idleness, and never
  to load another model on demand. You can still unload it yourself.

## Name a model in a request

A request names a model in its `model` field. You can use one of these names:

| Name | Example | Where it comes from |
|---|---|---|
| Served name | `example-model-7b` | The name of the model file or folder. A loaded model answers to it. |
| Model ID | `lib/example-model-7b` | The ID of the model in the library. |
| Short name | `coder` | A name that you set for the model. It is optional. |

Use the model ID or the short name when two models share a served name. A name that fits two
models gets the error `model_ambiguous`. Send one of the model IDs that the error lists.

To set a short name:

1. Send `PUT /api/v1/models/{id}/facts` with the admin token. Put the short name in `alias`.
2. Send the other fields as well, such as `"max_output_tokens": null`. The `PUT` replaces every fact
   that you set for the model.
3. Check the answer. `request_name` shows the name that a request sends for the model.
4. Send `GET /v1/models`. The `id` of the model is now the short name.

To set a short name in the workbench:

1. On the **Models** page, select the model.
2. Open **What clients are told**.
3. Type the name in **Short name**. To remove it, clear the field.
4. Select **Save what clients are told**.

The line **Name to use in requests** shows the name that a request sends. Select **Copy** to copy it.

A short name must be 1 to 64 lower case letters, digits, dots or dashes. It must start and end with a
letter or a digit. No other model can have the same name, and a draft model takes none.

## Choose launch settings in a request

From version 0.7.0, a recipe is a named set of launch settings for one model. A request chooses it
with a colon and the name of the recipe after the model name.

To save a recipe in the workbench:

1. Open **Models**, and open the settings of the model.
1. Open **Advanced settings**.
1. Change the settings.
1. Open **Recipes**. The box at the end of the section lists the settings that the recipe holds.
1. Type a name in **Recipe name**.
1. Select **Save as a recipe**.
1. In the row of the recipe, select **Copy** to copy the name for requests, such as `example-model-7b:long`.

About the settings of a recipe:

- A recipe that you save in the workbench holds the settings that **Settings for this load** lists, without the full context of the model.
  When the list shows the full context, a load with the recipe adds it.
- To keep the proposed value in a changed form, select **Use the proposed settings** first.
- To load the model with a recipe, select **Load** in the row of the recipe.
- To load the model with a recipe in the terminal, run `spork load MODEL --recipe NAME`.

To save a recipe in the terminal, run this command:

```
spork recipes set MODEL long --from-current max-context=32768
```

- `--from-current` keeps the settings that a load uses now, such as the RAM cap.
- With `--from-current`, the recipe also holds the context size in use. Here the pair `max-context=32768` replaces it.
- [Manage recipes from the terminal](cli.md#manage-recipes-from-the-terminal) lists the other commands.

| Request `model` | Result |
|---|---|
| `example-model-7b` | The model as it is loaded. When it is not loaded, Spork loads it with its saved settings. |
| `example-model-7b:long` | The model with the recipe `long`. |
| `example-model-7b:unknown` | 404 `recipe_not_found`, when the model is loaded or loads on demand. Nothing loads or stops. |

A recipe replaces the saved settings of the model. It does not add to them.

Put every setting that the model needs into the recipe.

On an RTX Spark, the recipe needs the RAM cap `resident-budget-gib`. A recipe without it starts the
model with no RAM cap ([the API](../api.md) names the cap).

To save a recipe with the API, send `PUT /api/v1/models/{id}/recipes/{name}` with the body below. The name is 1
to 32 lower case letters, digits, dots or dashes.

Replace `basalt-example-7b-4f2a9c1d` with the ID of your model. The ID has no slash.

```
PUT /api/v1/models/basalt-example-7b-4f2a9c1d/recipes/long
{"options": {"max-context": 32768, "resident-budget-gib": 8}}
```

The cap `8` is the proposal in [Proposed settings](#proposed-settings) for a split of 96 GB to the
GPU on an RTX Spark. The context `32768` is an example value, not a proposal.

On another machine, use the values that Spork proposes for that machine. Use the context that your
model needs.

Then send the name with the recipe in a request. Replace `example-model-7b` with the name of your
model:

```
{"model": "example-model-7b:long", "messages": [{"role": "user", "content": "Hello"}]}
```

**Two clients that ask for two recipes of one model make Spork reload the model each time.** Use one
recipe for both, or send the name without a recipe.

## Send a request

These examples use `curl.exe`, which Windows 11 includes. They send the body from a file, which
works the same in PowerShell and in the Command Prompt.

Replace `spork_EXAMPLE` with your key, and
`example-model-7b` with the name of your model. Leave out the key header while no key exists.

The gateway takes JSON only. Always send `Content-Type: application/json`.

### The OpenAI API

1. Save this as `chat.json`:

   ```json
   {"model": "example-model-7b", "messages": [{"role": "user", "content": "Say hello."}]}
   ```

2. Send it:

   ```
   curl.exe http://127.0.0.1:7775/v1/chat/completions -H "Authorization: Bearer spork_EXAMPLE" -H "Content-Type: application/json" --data-binary "@chat.json"
   ```

### The Anthropic API

1. Save this as `messages.json`:

   ```json
   {"model": "example-model-7b", "max_tokens": 256, "messages": [{"role": "user", "content": "Say hello."}]}
   ```

2. Send it:

   ```
   curl.exe http://127.0.0.1:7775/v1/messages -H "x-api-key: spork_EXAMPLE" -H "Content-Type: application/json" --data-binary "@messages.json"
   ```

To see the names that the gateway serves, call `GET /v1/models` with a key of the scope
`inference+models`:

```
curl.exe http://127.0.0.1:7775/v1/models -H "Authorization: Bearer spork_EXAMPLE"
```

In demo mode the pretend models answer these requests: `GET /v1/models` lists their names. The
[API reference](../api.md) describes every route and error.

## Use the gateway from another machine

The gateway can listen on an address that other machines on your network reach. Then every request
needs a key, also from this machine, except the health check.

**The connection is not encrypted.** Anybody who can watch the network can read the keys, the prompts, and the replies. Use this only on a network that you trust.

1. Create a key, if none exists. Spork refuses a network address while no key exists.
2. Open the **Settings** page, then open **Gateway and network settings**.
3. Under **Gateway**, set **Address** to **Every address**, or to **One address** with an IP address of this machine.
4. Select **Save**. Spork listens on the new address at once. **Base URL for clients** shows the addresses to use.
5. If Windows asks whether Spork may use the network, allow it for the networks that you trust.
   Spork changes no firewall rule.
6. On the other machine, use the IP address of this machine, such as
   `http://192.0.2.10:7775/v1`. The gateway does not answer under a host name.

To do the same from the command line, run these commands in this order, then restart Spork:

```
spork config set gateway.lan true
spork config set gateway.host 0.0.0.0
```

Under WSL2, see [Reach Spork under WSL2 from another device](install.md#reach-spork-under-wsl2-from-another-device).

If Spork starts with a network address and no key, it listens on `127.0.0.1` only, and the **Settings**
page says why. While the gateway listens on a network address, Spork refuses to revoke the last key.

To return to this machine only, set **Address** to **This machine only**.

## Proposed settings

On an RTX Spark, Spork proposes launch settings for some models. Each value comes from a
measurement that [Field notes](../field-notes.md) FN-46 records.

| Engine | Setting | Value | When |
|---|---|---|---|
| Basalt | `resident-budget-gib` | 8 | Windows sees 29 to 32 GiB of RAM (96 GB given to the GPU). |
| Basalt | `resident-budget-gib` | 16 | Windows sees 45 to 48 GiB of RAM (80 GB given to the GPU), and the model is larger than the GPU share. |

Other memory splits get no proposal. A model without a proposal shows none on the **Models** page.
When Spork cannot tell whether the machine is an RTX Spark, or cannot read the model files, the
**Models** page says so.

Spork shows a proposal on the **Models** page, beside each field of the model settings. A proposal
shows its value, the value that it replaces, and its field note.

When you load a model, Spork uses the first of items 1 to 3 that has any setting, as a whole, and
ignores the rest.

1. The settings that you send with the load.
2. The saved settings of the model.
3. The proposal, when the model has no saved settings and you do not ignore it.
4. The engine default for each setting that items 1 to 3 do not set. On an engine whose cache grows
   with the conversation, the context length defaults to the full context of the model.

To manage a proposal:

- To put the proposed values into the launch settings of the model, select **Use the proposed settings**. Spork does not
  load the model when you select it.
- To stop the proposal for one model, select **Ignore the proposal**. The saved settings of the
  model do not change.
  - Saving at least one setting keeps the choice.
  - Saving no setting clears the saved settings and the choice, as a clear does.
- To get the proposal back, select **Show the proposal again**, or clear the saved settings of the
  model.
