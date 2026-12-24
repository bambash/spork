# Models

This page explains the model library, the catalog, Hugging Face search, downloads, Prep, and how to
delete a model.

## The library and its folders

The **Models** page has three tabs:

| Tab | What it holds |
|---|---|
| **On this machine** | The models on your disk, the disk space, the running model, Prep, and the model folders |
| **Discover** | The catalog, the Hugging Face search, and the downloads |
| **Engines** | The engines, their versions, and their folders. See [Engines](engines.md) |

You can bookmark each tab, a repo, and an engine:

| Address | What it opens |
|---|---|
| `/models` | The **On this machine** tab |
| `/models/discover` | The **Discover** tab |
| `/models/discover?repo=<owner>/<name>` | One Hugging Face repo |
| `/models/engines` | The **Engines** tab |
| `/models/engines?engine=<engine>` | One engine: `basalt`, `llamacpp`, or `vllm` |

When you open the address of a repo, Spork asks the Hugging Face Hub for that repo.

The **Models** page lists every model in your model folders: Basalt packs, GGUF files, and safetensors
checkpoints. Spork reads each folder and its subfolders, two levels deep. It scans only the folders
that you name, never the whole disk.

One scan reads at most 10,000 files and folders, over all model folders together. When the folders
hold more, some models can be missing from the **Models** page, and the daemon log says so. Keep
other files out of the model folders.

Spork leaves out a GGUF model with a missing, unreadable or cut-short file, and the daemon log says
which. The model appears when its files are whole. See
[A model is missing from the list](../troubleshooting.md#a-model-is-missing-from-the-list).

Spork has two kinds of model folder:

- The **main folder**. Spork downloads into it, and can delete models in it. It has no default:
  you choose it.
- **Other folders**. Spork reads models from them and never writes there.

To set the folders:

1. Open the **Models** page.
2. Select **Model folders**. The section opens by itself when no main folder is set.
3. Type the full path of the main folder, then select **Save**. The change takes effect at once.
4. To add another folder, such as one that another program downloads into, type its full path, then
   select **Add**.

You can also set them with `spork config set models.dir <folder>` and
`spork config set models.extra_dirs <folder> <folder>`. Restart Spork after such a change.

The **Models** page lists the models first. These sections are closed until you select them:

| Section | Shows |
|---|---|
| **Running model** | The loaded model: its state, its launch settings, its command line and its engine log. |
| **When Spork unloads a model** | The rule for an idle unload, and the pin of a model. It opens when the rules cannot be read. |
| **Disk space** | The size of each format and each folder, and the models that were downloaded more than once. |
| **Prep** | The conversion of a model into a Basalt pack. It opens when a conversion runs. |
| **Model folders** | The main folder and the other folders. It opens when no main folder is set. |

- From version 0.7.0, the **Models** page lists each item of the model folders that the list leaves out, such as a link or an incomplete file, with its reason. Open the line under the list to see the names.

To load a model, select **Load** in its row.

To change its launch settings, select the settings button of the row, the icon with sliders. A panel
opens under the table. It shows the files of the model and its settings.

## The model table

The **Models** page lists each model in a table. Each row has these columns:

| Column | Shows |
|---|---|
| **Favorite** | The star. See [Favorites](#favorites). |
| **Model** | The name, the format, the context length, and whether the model reads images. |
| **State** | Whether the model is loaded, loading, unloading, or on the disk. |
| **Fit** | The memory fit of the model. See [Check the memory fit](serving.md#check-the-memory-fit). |
| **Size** | The size of the files on the disk. |
| **Engine** | The engine that runs the model. |
| **Action** | **Load** or **Unload**, the settings button, and the menu of the row. |

To find a model, type in the **Search models** field. The search matches the name, the engine, the
format, and the location of the model.

To load a model, select **Load** in its row. To unload it, select **Unload**. Serving and loading are
described in [Load a model](serving.md#load-a-model).

## Favorites

To mark a model as a favorite, select its star. A favorite moves to the top of the table.

Draft models and files of an unknown type stay at the end of the table, also as favorites.

To remove the favorite, select the star again.

| Item | Behavior |
|---|---|
| Where Spork keeps the list | The local storage of this browser, at this address |
| What Spork keeps | The IDs of the models. No name, path, or other text |
| Other browsers and devices | They do not get the favorites |
| A model that you removed | Spork drops its ID the next time it saves the list |

## Downloads in the table

A download that is queued, running, paused, or failed shows as a row at the end of the table. Its row
has:

- Its state in words, and its progress.
- The **Pause**, **Resume**, or **Retry** button.
- The menu of the row, with **Cancel download**. Spork asks before it cancels.

A failed download shows its reason in its row. When a download finishes, its model shows as a normal
row. A cancelled download stays on the **Discover** tab of the **Models** page.

## Add a model and the disk space

**Add a model**, beside the **Library** heading of the **On this machine** tab, opens the **Discover** tab. Spork hides
the button while the library is empty and the table shows no download. An empty library has the link **Find a model** instead.

Above the table, the disk line shows the size of your models. When Spork has a reading, it also shows
the free space of the disk of the models folder. Without a reading, the line shows the size only.

## The catalog

The **Discover** tab of the **Models** page has a short list of models that Spork knows to run, under **Verified models**.
Each entry names the engine that it was checked with, the speeds that were measured, the device that
they were measured on, and the source of each claim. The catalog is part of the Spork program, and
Spork fetches no newer copy.

Each entry with a download source has **Memory fit**, which says whether the model fits the memory of
this machine. The section shows only when Spork has a working engine.

Its labels are those of the **Models** page. [Check the memory fit](serving.md#check-the-memory-fit)
explains them.

To see the numbers, open **Memory fit**. The check does not cover the disk space for the download.

## Search Hugging Face

1. Open the **Discover** tab of the **Models** page.
2. Under **Search the Hugging Face Hub**, type a search and select **Search**. Spork asks the Hub when
   you search. To filter by format, task, or order, open **Search options** first.
3. Open a result to see its model card and its **Choices**: the files or sets of files that you can
   download.

Some repos are gated: the Hub gives their files only to an account that accepted their terms. For a
gated repo:

1. Accept the terms of the repo on the Hugging Face website.
2. Sign in with the Hugging Face command-line tool. It saves a token.

Spork reads the token from the same places as the Hugging Face tools: the variable `HF_TOKEN`, then
`HUGGING_FACE_HUB_TOKEN`, then the token file of the Hugging Face tools. It reads the token at each
request, and it never stores, prints, or logs the token.

## Download a model

1. Choose the main models folder first. A download needs it. Until you do, each **Download** is off,
   and the page links to **Model folders**.
2. On the **Discover** tab of the **Models** page, open a repo and select **Download** on a choice.
3. Follow the download in the **Downloads** list.

Spork writes each download into a new folder directly inside the main models folder. Before it
starts, it checks that the disk keeps at least 2 GB free after the download.

A download resumes after a stop. If the network or Spork stops, the files that arrived stay, and
**Retry** goes on from there. You can pause, resume, and cancel a download in the list.

Spork checks each file when it arrives: its size, and its SHA-256 when the Hub states one. A file
that fails the check is deleted, and **Retry** downloads it again. The model shows in the library
once every file has passed its check.

Or run `spork pull`. See [List and download models](cli.md#list-and-download-models).

## Convert a model to a Basalt pack

Prep converts a model into a Basalt pack. It adds the pack to the main models folder. The source
files do not change.

The **Prep** section of the **Models** page offers these recipes:

| Recipe | Source | Architecture | Format |
|---|---|---|---|
| **DeepSeek V4.1 GGUF to a Basalt pack** | GGUF file | `deepseek41` | GGUF file |
| **GLM-5.3-Flash GGUF to a Basalt pack** | GGUF file | `glm5-next` | GGUF file |
| **Qwen4 MoE checkpoint to a Basalt pack** | Checkpoint | `qwen4_moe`, `qwen4_moe_text`, `qwen4_exp`, `qwen4_exp_text`, `qwen4`, `qwen4_text` | Checkpoint folder |
| **DeepSeek V4.1 checkpoint to a Basalt pack** | Checkpoint | `deepseek_v41` | Checkpoint folder |
| **Qwen3.5-family NVFP4 checkpoint to a Basalt pack** | Checkpoint | `qwen3_5`, `qwen3_5_text` | NVFP4 checkpoint folder |
| **Muse Glimmer 1.5 NVFP4 checkpoint to a Basalt pack** | Checkpoint | `muse_glimmer` | NVFP4 checkpoint folder |

The recipe list marks a recipe that is not tested on an RTX Spark.

To convert a model:

1. Open the **Models** page.
2. Under **Prep**, choose the **Model**.
3. Choose the **Recipe**.
4. Select **Check**.
5. Read each reason under **Before you start** that blocks a start. **Start prep** stays off
   until no reason is left.
6. Select **Start prep**.
7. In the dialog, select **Start prep**.

Keep these limits in mind:

- **Qwen3.5-family NVFP4 checkpoint to a Basalt pack** takes only the 27B size, as an NVFP4
  checkpoint. A GGUF file of the Qwen3.5 family is listed with this recipe. **Check** refuses it,
  because the recipe reads a checkpoint.
- **Muse Glimmer 1.5 NVFP4 checkpoint to a Basalt pack** takes only the NVFP4 release that NVIDIA
  Model Optimizer exported with `MIXED_PRECISION`.
- A pack that Prep makes has no tuned drafter. It decodes slower than a published pack. Use a
  published pack from the **Discover** tab of the **Models** page when one exists.
- A conversion can take hours. Keep the laptop plugged in and awake until it ends.
- During the conversion, the job view shows the time since the start. The conversion can take
  several minutes at a time with no visible progress.
- A notification tells you when a conversion ends or fails, or when Spork stopped unexpectedly during it.
  A conversion that you cancel raises none.

### Versions of Basalt that prep supports

Prep uses the default copy of Basalt. When Spork has no recipe for its version, **Prep** offers no
model and names the versions that it supports.

Do one of these:

- Make a copy with a supported version the default. On the **Engines** tab, open **Details and
  sources**, then select **Make default** on that copy. Or run
  `spork engines default basalt VERSION`.
- [Update Spork](install.md#update-spork).

If you have no copy with a supported version, install one first. Run
`spork engines install basalt VERSION`.

### Files that a checkpoint needs

A checkpoint folder needs the files of its recipe. **Check** finds most faults in these files
before a start, and names the file. It also refuses a draft head in a file that the converter does
not read.

| Recipe | Files in the folder |
|---|---|
| Qwen4 MoE | `config.json`, numbered weight files, and a tokenizer |
| Qwen3.5 family | `config.json` with a `vision_config`, numbered weight files that hold the draft head, a tokenizer, and `preprocessor_config.json` |
| Muse Glimmer 1.5 | `config.json`, numbered weight files, and a tokenizer |
| DeepSeek V4.1 | `config.json`, `model.safetensors.index.json`, `tokenizer.json`, and `tokenizer_config.json` |

- **Numbered weight files** are named `model-NNNNN-of-NNNNN.safetensors`. They are in the folder
  or in its `tensors` folder.
- **The draft head** is the set of tensors whose names start with `mtp.`. **Check** refuses a
  checkpoint whose draft head is in another weights file, such as `model-auxiliary.safetensors`,
  and in no numbered weight file.
- **A tokenizer** is `tokenizer.json` with `tokenizer_config.json`, or `tiktoken.model` with
  `tokenizer_config.json`. The `tokenizer.json` can also be in the `tokenizer-compat` folder.
- **The vision part** of a Qwen3.5-family checkpoint is required. The converter has no option that
  leaves it out, so **Check** refuses a text-only checkpoint. The weight files must hold every tensor
  of the vision part in BF16, F32, or I64.
- **`preprocessor_config.json`** needs `image_mean` and `image_std`. If **Check** refuses the file,
  get it from the base model.

Some faults show only when the converter runs, such as a `tokenizer.json` with another split
pattern. The failed job then shows the last error line of the converter. The newest log in the
`logs/prep` folder of the Spork home folder has the full output.

## Delete a model

You can delete a model of the main models folder. Spork never deletes a model in another folder.

1. On the **Models** page, find the model in the table.
2. If the model is loaded, select **Unload** in its row.
3. Select the menu button of its row, then select **Delete**.
4. Read the list of paths and the size in the dialog.
5. Select **Delete** in the dialog.

Or run:

```
spork models rm <model>
```

`<model>` is the model ID, or its served name, short name, or display name when no other model has that name. The command prints every
path that it deletes, then asks you to type `delete`. Spork must be running.

A delete is final. There is no recycle bin and no undo.
