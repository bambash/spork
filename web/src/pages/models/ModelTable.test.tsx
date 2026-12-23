import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { ModelKindDraft, ModelKindOther, type Instance, type Model } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import type { ModelLoad } from "../serve/swap";
import { ModelTable, type ModelTableProps } from "./ModelTable";
import { RowProgress } from "./RowProgress";
import { UnloadDialog } from "./UnloadDialog";

/** A model with invented values. */
function model(overrides: Partial<Model>): Model {
  return {
    id: "gguf-tern-9b-0a1b2c3d", name: "Tern 9B", engine: "llamacpp", format: "gguf",
    size_bytes: 1_048_576, context_length: 4096, vision: false, demo: false,
    path: "/models/main/tern-9b.gguf", ...overrides,
  };
}

const tern = model({});
const plover = model({ id: "basalt-plover-3b-1a2b3c4d", name: "Plover 3B", engine: "basalt", format: "basalt_pack" });
const draft = model({ id: "gguf-kestrel-0b5", name: "Kestrel Draft 0.5B", kind: ModelKindDraft });
const unknown = model({ id: "gguf-invented-stats", name: "invented-stats.gguf", kind: ModelKindOther, engine: "" });

/** A load with nothing running. */
function idleLoad(): ModelLoad {
  return {
    pending: null,
    failed: null,
    pinned: null,
    cancelled: null,
    cancelFailed: null,
    start: vi.fn(),
    confirmPinned: vi.fn(),
    cancel: vi.fn(),
    dismiss: vi.fn(),
    dismissCancel: vi.fn(),
  };
}

function setup(overrides: Partial<ModelTableProps> = {}) {
  const props: ModelTableProps = {
    models: [tern, plover],
    instances: [],
    load: idleLoad(),
    fitOf: () => null,
    engineName: (id) => id,
    openId: null,
    deletable: () => true,
    onLoad: vi.fn(),
    onUnload: vi.fn(),
    onPanel: vi.fn(),
    onDelete: vi.fn(),
    favorites: new Set(),
    onFavorite: vi.fn(),
    downloads: [],
    onCancelDownload: vi.fn(),
    ...overrides,
  };
  render(
    <PrefsProvider>
      <ModelTable {...props} />
    </PrefsProvider>,
  );
  return props;
}

const TABLE = "Models that Spork found on this machine";

describe("ModelTable", () => {
  test("has the roles of a table, its rows, its row headers and its column headers", () => {
    setup();
    expect(screen.getByRole("table", { name: TABLE })).toBeInTheDocument();
    expect(screen.getAllByRole("row")).toHaveLength(3);
    expect(screen.getAllByRole("rowheader")).toHaveLength(2);
    expect(screen.getAllByRole("columnheader")).toHaveLength(7);
  });

  test("names every action with its model", () => {
    setup();
    const names = within(screen.getAllByRole("row")[1] as HTMLElement)
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label"));
    expect(names).toEqual(["Favorite: Tern 9B", "Load Tern 9B", "Load settings of Tern 9B", "Actions for Tern 9B"]);
  });

  test("a model that will not fit keeps its Load, enabled, and it is not the primary button", () => {
    setup({ fitOf: (entry) => (entry.id === tern.id ? "will_not_fit" : null) });
    const fits = screen.getByRole("button", { name: "Load Plover 3B" });
    expect(fits.className).toMatch(/primary/);
    const wont = screen.getByRole("button", { name: "Load Tern 9B" });
    expect(wont).toBeEnabled();
    expect(wont.className).not.toMatch(/primary/);
  });

  test("Load of other rows is off while another model loads, and the row of the loading model has Unload", () => {
    const loading = fakeInstance({ id: "i-plover", model: plover.id, model_name: plover.name, state: "loading" });
    setup({ instances: [loading] });
    expect(screen.getByRole("button", { name: "Load Tern 9B" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Unload Plover 3B" })).toBeEnabled();
  });

  test("a draft and a file of an unknown type have no Load and a Files button", () => {
    setup({ models: [draft, unknown] });
    expect(screen.queryByRole("button", { name: /^Load / })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Files of Kestrel Draft 0.5B" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Files of invented-stats.gguf" })).toBeInTheDocument();
  });

  test("the star of a favorite is pressed, and a click on it calls back with the model", async () => {
    const user = userEvent.setup();
    const props = setup({ favorites: new Set([tern.id]) });
    expect(screen.getByRole("button", { name: "Favorite: Tern 9B" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Favorite: Plover 3B" })).toHaveAttribute("aria-pressed", "false");
    await user.click(screen.getByRole("button", { name: "Favorite: Plover 3B" }));
    expect(props.onFavorite).toHaveBeenCalledWith(plover.id);
  });

  test("a click on Load calls back with the model", async () => {
    const user = userEvent.setup();
    const props = setup();
    await user.click(screen.getByRole("button", { name: "Load Tern 9B" }));
    expect(props.onLoad).toHaveBeenCalledWith(tern);
  });

  test("a loading row shows its progress, and a bar without a value claims none", () => {
    const loading = fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "loading", progress: 0.5 });
    setup({ instances: [loading] });
    expect(screen.getByRole("progressbar", { name: "Loading" })).toHaveAttribute("aria-valuenow", "50");
  });
});

// The style sheet of the table, as text. The rules that keep a long name on one line are the ones under test.
const sheet = import.meta.glob<string>("./ModelTable.module.css", { query: "?raw", import: "default", eager: true });
const css = Object.values(sheet)[0] ?? "";

describe("the layout of the table", () => {
  test("a long name, state, fit and engine wrap with two-class selectors, which beat the rule of the Table", () => {
    expect(css).toMatch(/\.row > \.name,[\s\S]*?\{\s*white-space: normal;/);
    expect(css).toMatch(/\.row > \.engine[\s\S]*?\{\s*white-space: normal;/);
    expect(css).not.toMatch(/(^|\n)\s*\.name \{/);
  });

  test("the size keeps one line at table width, so a narrow column does not break inside its unit", () => {
    expect(css).not.toMatch(/\.row > \.size[,\s]/);
  });

  test("the buttons of a row stay on one line at table width, and wrap in a card", () => {
    const card = css.indexOf("@container");
    expect(card).toBeGreaterThan(0);
    expect(css.slice(0, card)).toMatch(/\.actionRow \{\s*display: flex;\s*flex-wrap: nowrap;/);
    expect(css.slice(card)).toMatch(/\.actions \.actionRow \{\s*flex-wrap: wrap;/);
  });

  test("the loaded row is painted once, on the row, with clear space at the first cell", () => {
    expect(css).toMatch(/\.loaded \{\s*background: var\(--basil-wash\);\s*box-shadow: inset 3px 0 0 var\(--basil\);/);
    expect(css).not.toMatch(/\.loaded > (th|td)/);
    expect(css).toMatch(/\.table \.row > \.name \{\s*padding-left: var\(--space-3\);/);
    expect(css).toMatch(/\.table \.row \{\s*padding: var\(--space-2\) var\(--space-3\);/);
  });

  test("the size is a number: its header and its cells are right-aligned", () => {
    setup();
    expect(screen.getByRole("columnheader", { name: "Size" }).className).toMatch(/numeric/);
    const row = screen.getAllByRole("row")[1] as HTMLElement;
    expect(within(row).getByText("1 MB").className).toMatch(/numeric/);
  });

  test("the badges of a model share the line of its facts", () => {
    setup({ models: [model({ demo: true, name: "Demo Tern" })] });
    const badge = screen.getByText("Demo");
    expect(badge.parentElement?.className ?? "").toMatch(/facts/);
  });

  test("the Load of other rows is plain while a model is loaded, and primary while none is", () => {
    const loaded = fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready" });
    setup({ instances: [loaded] });
    expect(screen.getByRole("button", { name: "Load Plover 3B" }).className).toMatch(/plain/);
  });

  test("the Load is primary for a model that fits when none is loaded", () => {
    setup();
    expect(screen.getByRole("button", { name: "Load Plover 3B" }).className).toMatch(/primary/);
  });

  test("the state text wraps: its status, one level under the state cell, takes normal white space", () => {
    expect(css).toMatch(/\.row \.stateRow > span \{\s*white-space: normal;/);
  });

  test("the card block shows the table and its body as blocks, and its cells wrap", () => {
    const card = css.slice(css.indexOf("@container (max-width: 46rem)"));
    expect(card).toMatch(/\.table table,\s*\.table tbody \{\s*display: block;/);
    expect(card).toMatch(/\.table \.row > td,\s*\.table \.row > th \{[\s\S]*?white-space: normal;/);
  });
});

describe("RowProgress", () => {
  test("has no value when the engine reports none", () => {
    render(<RowProgress label="Loading" value={null} />);
    const bar = screen.getByRole("progressbar", { name: "Loading" });
    expect(bar).not.toHaveAttribute("aria-valuenow");
  });
});

describe("UnloadDialog", () => {
  test("says how many replies it cuts, and starts on the safe answer", async () => {
    const user = userEvent.setup();
    const onUnload = vi.fn();
    const instance: Instance = fakeInstance({ model: tern.id, model_name: tern.name, state: "ready", in_flight: 2 });
    render(
      <PrefsProvider>
        <UnloadDialog instance={instance} onUnload={onUnload} onClose={vi.fn()} />
      </PrefsProvider>,
    );
    expect(screen.getByRole("alertdialog", { name: "Unload Tern 9B?" })).toBeInTheDocument();
    expect(screen.getByText("It answers 2 requests now. An unload cuts the replies.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep it loaded" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Unload" }));
    expect(onUnload).toHaveBeenCalledTimes(1);
  });
});

describe("the word of a loaded row whose engine failed inside a request", () => {
  test("has the caution tone for Engine stopped, and the good tone for Loaded", () => {
    const fault = fakeInstance({
      id: "i-tern", model: tern.id, model_name: tern.name, state: "ready",
      engine_fault: { phase: "stopped", count: 1, last_at: "2026-01-01T12:00:00Z", message: "" },
    });
    setup({ instances: [fault] });
    const icon = screen.getByText("Engine stopped").parentElement?.querySelector("svg");
    expect(icon?.getAttribute("class") ?? "").toContain("cautionIcon");
  });

  test("keeps the good tone for a loaded row with no fault", () => {
    setup({ instances: [fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready" })] });
    const icon = screen.getByText("Loaded").parentElement?.querySelector("svg");
    expect(icon?.getAttribute("class") ?? "").toContain("goodIcon");
  });
});
