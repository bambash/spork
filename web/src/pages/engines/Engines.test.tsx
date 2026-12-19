import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import type { Engine, Model } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModel } from "../../test/fakeDaemon";
import { Engines } from "./Engines";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

async function renderEngines(daemon = new FakeDaemon()) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/engines" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** One engine in each state. Invented values. */
const basalt: Engine = {
  id: "basalt", name: "Basalt", formats: ["basalt_pack"], state: "working", folder: "/engines/basalt",
  program: "/engines/basalt/bin/basalt", version: "0.8.0", problem: "",
  installations: [],
};
const llama: Engine = {
  id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "failed", folder: "/engines/llama",
  program: "/engines/llama/llama-server", version: "", problem: "The program did not answer in time.",
  installations: [],
};
const vllm: Engine = {
  id: "vllm", name: "vLLM", formats: ["safetensors"], state: "not_found", folder: "", program: "", version: "",
  problem: "",
  installations: [],
};

/** Models of the engines. Invented values. */
function model(id: string, engine: string): Model {
  return {
    id, name: id, engine, format: "gguf", size_bytes: 1_048_576, context_length: 4096,
    vision: false, demo: false, path: `/models/main/${id}`,
  };
}

function machineDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.engines = [basalt, llama, vllm];
  daemon.models = [model("tern", "llamacpp"), model("plover", "basalt"), model("gull", "llamacpp")];
  return daemon;
}

describe("Engines", () => {
  test("shows one card per engine with what Spork found, Basalt first", async () => {
    await renderEngines(machineDaemon());
    const region = await screen.findByRole("region", { name: "Known engines" });
    const cards = await within(region).findAllByRole("group");
    expect(cards.map((card) => within(card).getByRole("heading").textContent)).toEqual(["Basalt", "llama.cpp", "vLLM"]);

    const basaltCard = screen.getByRole("group", { name: "Basalt" });
    expect(within(basaltCard).getByText("Found and working")).toBeInTheDocument();
    expect(
      within(basaltCard).getByText("The main engine of Spork, which serves Basalt packs on the GPU of this machine."),
    ).toBeInTheDocument();
    expect(within(basaltCard).getByText("BASALT_PACK")).toBeInTheDocument();
    expect(within(basaltCard).getByText("/engines/basalt")).toBeInTheDocument();
    expect(within(basaltCard).getByText("/engines/basalt/bin/basalt")).toBeInTheDocument();
    expect(within(basaltCard).getByText("0.8.0")).toBeInTheDocument();

    const llamaCard = screen.getByRole("group", { name: "llama.cpp" });
    expect(within(llamaCard).getByText("Found, but the probe failed")).toBeInTheDocument();
    expect(within(llamaCard).getByText("The program did not answer in time.")).toBeInTheDocument();
    expect(within(llamaCard).getByText("Not known")).toBeInTheDocument();

    const vllmCard = screen.getByRole("group", { name: "vLLM" });
    expect(within(vllmCard).getByText("Not found")).toBeInTheDocument();
    expect(within(vllmCard).getByText("Advanced")).toBeInTheDocument();
    expect(within(vllmCard).getByText(/Add the folder that holds a copy of this engine/)).toBeInTheDocument();
    expect(within(vllmCard).queryByText("Folder")).not.toBeInTheDocument();

    expect(screen.queryByRole("button", { name: /install/i })).not.toBeInTheDocument();
  });

  test("counts the models that each engine would serve, with a link to Models", async () => {
    await renderEngines(machineDaemon());
    const llamaCard = await screen.findByRole("group", { name: "llama.cpp" });
    expect(await within(llamaCard).findByText(/Models on this machine for this engine: 2/)).toBeInTheDocument();
    expect(within(llamaCard).getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
    const vllmCard = screen.getByRole("group", { name: "vLLM" });
    expect(within(vllmCard).getByText(/Models on this machine for this engine: 0/)).toBeInTheDocument();
  });

  test("shows the fake engine in demo mode, without engine folders", async () => {
    const daemon = new FakeDaemon();
    daemon.engineFolderService = "off";
    daemon.models = [fakeModel];
    await renderEngines(daemon);
    const card = await screen.findByRole("group", { name: "Fake engine" });
    expect(within(card).getByText("Found and working")).toBeInTheDocument();
    expect(within(card).getByText("A pretend engine for the demo, which loads no real model.")).toBeInTheDocument();
    expect(await within(card).findByText(/Models on this machine for this engine: 1/)).toBeInTheDocument();
    expect(await screen.findByText("Engine folders are not available")).toBeInTheDocument();
  });

  test("says when the daemon has no engine list", async () => {
    const daemon = new FakeDaemon();
    daemon.engineService = "off";
    await renderEngines(daemon);
    expect(await screen.findByText("The engine list is not available")).toBeInTheDocument();
  });
});

describe("the engine folders", () => {
  test("shows the folders that Spork looks in", async () => {
    await renderEngines();
    const list = await screen.findByRole("list", { name: "Folders" });
    expect(within(list).getByText("/engines/basalt")).toBeInTheDocument();
  });

  test("adds a folder and looks for the engines again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("group", { name: "Fake engine" });
    const before = daemon.engineReads;
    await user.type(await screen.findByRole("textbox", { name: "Folder to add" }), " /engines/llama ");
    await user.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(daemon.engineFolderSaves).toEqual([{ dirs: ["/engines/basalt", "/engines/llama"] }]));
    expect(await within(screen.getByRole("list", { name: "Folders" })).findByText("/engines/llama")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Folder to add" })).toHaveValue("");
    expect(await screen.findByText("Saved. Spork looks in the new folders now.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.engineReads).toBeGreaterThan(before));
  });

  test("removes a folder", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove /engines/basalt" }));
    await waitFor(() => expect(daemon.engineFolderSaves).toEqual([{ dirs: [] }]));
    expect(await screen.findByText("No engine folder is set.")).toBeInTheDocument();
  });

  test("shows a refused folder beside its field", async () => {
    const message = "Spork finds no folder at /engines/nothing. Give the full path of a folder that exists on this machine.";
    const daemon = new FakeDaemon();
    daemon.refuseEngineFolders = { status: 400, code: "folder_not_found", message, field: "dirs" };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const field = await screen.findByRole("textbox", { name: "Folder to add" });
    await user.type(field, "/engines/nothing");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByText("The engine folders were not saved.")).not.toBeInTheDocument();
  });

  test("shows a failed save that no field explains", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseEngineFolders = { status: 500, code: "file_unwritable", message: "The config file cannot be written.", field: "" };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove /engines/basalt" }));
    expect(await screen.findByText("The engine folders were not saved.")).toBeInTheDocument();
    expect(screen.getByText("The config file cannot be written.")).toBeInTheDocument();
  });

  test("asks for a path before it sends an add", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("textbox", { name: "Folder to add" });
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Type the full path of a folder.")).toBeInTheDocument();
    expect(daemon.engineFolderSaves).toEqual([]);
  });

  test("looks again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("group", { name: "Fake engine" });
    const before = daemon.engineReads;
    await user.click(await screen.findByRole("button", { name: "Look again" }));
    await waitFor(() => expect(daemon.engineReads).toBe(before + 1));
  });
});
