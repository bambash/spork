# Models

This page explains the model library, the catalog, Hugging Face search, downloads, and how to
delete a model.

## The library and its folders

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
2. Under **Model folders**, type the full path of the main folder.
3. Add other folders, such as a folder that another program downloads into.
4. Save. The change takes effect at once.

You can also set them with `spork config set models.dir <folder>` and
`spork config set models.extra_dirs <folder> <folder>`. Restart Spork after such a change.

The **Models** page also shows how much space each folder takes, and models that were downloaded more
than once.

To load a model from the **Library**, select the model, then select **Load**. Its row also shows where its files are. Select **Advanced settings** in the row to change its launch settings.

## The catalog

The **Discover** page has a short list of models that Spork knows to run, under **Verified models**.
Each entry names the engine that it was checked with, the speeds that were measured, the device that
they were measured on, and the source of each claim. The catalog is part of the Spork program, and
Spork fetches no newer copy.

## Search Hugging Face

1. Open the **Discover** page.
2. Under **Search the Hugging Face Hub**, type a search, pick a format, and select **Search**.
   Spork asks the Hub only when you search.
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

1. Choose the main models folder first. A download needs it.
2. On the **Discover** page, open a repo and select **Download** on a choice.
3. Follow the download in the **Downloads** list.

Spork writes each download into a new folder directly inside the main models folder. Before it
starts, it checks that the disk keeps at least 2 GB free after the download.

A download resumes after a stop. If the network or Spork stops, the files that arrived stay, and
**Retry** goes on from there. You can pause, resume, and cancel a download in the list.

Spork checks each file when it arrives: its size, and its SHA-256 when the Hub states one. A file
that fails the check is deleted, and **Retry** downloads it again. The model shows in the library
once every file has passed its check.

## Delete a model

You can delete a model of the main models folder. Spork never deletes a model in another folder.

1. Unload the model first, on the **Serve** page.
2. On the **Models** page, under **Library**, select the model. Its row opens.
3. Select **Delete**.
4. Read the list of paths and the size in the dialog.
5. Select **Delete** in the dialog.

Or run:

```
spork models rm <model>
```

`<model>` is the model ID, or its name when no other model has that name. The command prints every
path that it deletes, then asks you to type `delete`. Spork must be running.

A delete is final. There is no recycle bin and no undo.
