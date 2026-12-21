import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, test } from "vitest";

import type { Instance, Model } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { ModelList } from "./ModelList";

afterEach(() => {
  window.localStorage.clear();
});

// Invented models: nine, so the filter shows. Engines and formats repeat on purpose.
function modelOf(id: string, name: string, engine: string, format: string, overrides: Partial<Model> = {}): Model {
  return { ...fakeModel, id, name, engine, format, demo: false, ...overrides };
}

const NINE: Model[] = [
  modelOf("tern-9b", "Tern 9B", "basalt", "gguf", { demo: true }),
  modelOf("heron-4b", "Heron 4B", "llamacpp", "gguf"),
  modelOf("plover-12b", "Plover 12B", "vllm", "safetensors"),
  modelOf("gannet-2b", "Gannet 2B", "basalt", "safetensors"),
  modelOf("avocet-30b", "Avocet 30B", "llamacpp", "gguf"),
  modelOf("curlew-7b", "Curlew 7B", "vllm", "gguf"),
  modelOf("dunlin-3b", "Dunlin 3B", "basalt", "gguf"),
  modelOf("egret-14b", "Egret 14B", "llamacpp", "safetensors"),
  modelOf("shrike-1b", "Shrike 1B", "vllm", "gguf"),
];

const LABEL = "Models that this Spork can serve";

interface HarnessProps {
  readonly models: Model[];
  readonly instances?: Instance[];
  readonly filter?: boolean;
  readonly fitOf?: ((model: Model) => string | null) | undefined;
}

// The list with its own open row, as the page holds it.
function Harness({ models, instances = [], filter, fitOf }: HarnessProps) {
  const [openId, setOpenId] = useState<string | null>(null);
  return (
    <ModelList
      models={models}
      instances={instances}
      fitOf={fitOf}
      openId={openId}
      label={LABEL}
      filter={filter}
      onToggle={(model) => setOpenId((old) => (old === model.id ? null : model.id))}
      onClose={() => setOpenId(null)}
      renderBody={(model) => (
        <>
          <p>Body of {model.name}</p>
          <button type="button" onClick={() => setOpenId(null)}>
            Finish
          </button>
        </>
      )}
    />
  );
}

function renderList(props: HarnessProps) {
  return render(
    <PrefsProvider>
      <Harness {...props} />
    </PrefsProvider>,
  );
}

describe("ModelList", () => {
  test("a closed row is one button with its open state, and the list has no table", () => {
    renderList({ models: NINE.slice(0, 3) });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.queryByRole("columnheader")).not.toBeInTheDocument();
    const buttons = screen.getAllByRole("button");
    expect(buttons).toHaveLength(3);
    for (const button of buttons) {
      expect(button).toHaveAttribute("aria-expanded", "false");
      const controls = button.getAttribute("aria-controls");
      expect(controls).not.toBeNull();
      expect(document.getElementById(controls ?? "")).not.toBeNull();
    }
  });

  test("the list is named by its label", () => {
    renderList({ models: NINE.slice(0, 3) });
    expect(screen.getByRole("list", { name: LABEL })).toBeInTheDocument();
  });

  test("a row shows its name, its facts and its badges", () => {
    renderList({ models: NINE.slice(0, 1) });
    const row = screen.getByRole("button", { name: /^Tern 9B/ });
    expect(row).toHaveTextContent("basalt");
    expect(row).toHaveTextContent("GGUF");
    expect(row).toHaveTextContent("8,192 tokens");
    expect(row).toHaveTextContent("Demo");
  });

  test("a row shows the state of its running instance", () => {
    const instances = [fakeInstance({ id: "i-1", model: "heron-4b", state: "ready" })];
    renderList({ models: NINE.slice(0, 2), instances });
    expect(screen.getByRole("button", { name: /^Heron 4B/ })).toHaveTextContent("Ready");
  });

  test("opening a row shows its body in place, and opening another closes it", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE.slice(0, 2) });
    const first = screen.getByRole("button", { name: /^Tern 9B/ });
    await user.click(first);
    expect(first).toHaveAttribute("aria-expanded", "true");
    const region = screen.getByRole("region", { name: /^Tern 9B/ });
    expect(within(region).getByText("Body of Tern 9B")).toBeInTheDocument();

    const second = screen.getByRole("button", { name: /^Heron 4B/ });
    await user.click(second);
    expect(first).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("Body of Tern 9B")).not.toBeInTheDocument();
    expect(second).toHaveAttribute("aria-expanded", "true");
  });

  test("Escape on the row button closes the row and returns the focus to it", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE.slice(0, 2) });
    const row = screen.getByRole("button", { name: /^Tern 9B/ });
    await user.click(row);
    expect(row).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).toHaveFocus();
  });

  test("Escape in the body of the row leaves it open", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE.slice(0, 2) });
    const row = screen.getByRole("button", { name: /^Tern 9B/ });
    await user.click(row);
    await user.tab();
    expect(screen.getByRole("button", { name: "Finish" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(row).toHaveAttribute("aria-expanded", "true");
  });

  test("the focus returns to the row when its body closes from inside", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE.slice(0, 2) });
    const row = screen.getByRole("button", { name: /^Tern 9B/ });
    await user.click(row);
    await user.click(screen.getByRole("button", { name: "Finish" }));
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).toHaveFocus();
  });

  test("the model with an active instance is the first row", () => {
    const instances = [fakeInstance({ id: "i-1", model: "plover-12b", state: "loading" })];
    renderList({ models: NINE.slice(0, 4), instances });
    const rows = screen.getAllByRole("button");
    expect(rows[0]).toHaveAccessibleName(/^Plover 12B/);
  });

  test("the filter shows above more than eight models and narrows by name, engine and format", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE });
    const filter = screen.getByRole("searchbox", { name: "Filter models" });
    expect(screen.getByText("Showing 9 of 9")).toBeInTheDocument();

    await user.type(filter, "heron");
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.getByText("Showing 1 of 9")).toBeInTheDocument();

    await user.clear(filter);
    await user.type(filter, "VLLM");
    expect(screen.getAllByRole("button")).toHaveLength(3);
    expect(screen.getByText("Showing 3 of 9")).toBeInTheDocument();

    await user.clear(filter);
    await user.type(filter, "safetensors");
    expect(screen.getAllByRole("button")).toHaveLength(3);
    expect(screen.getByText("Showing 3 of 9")).toBeInTheDocument();
  });

  test("the filter says so when no model matches", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE });
    await user.type(screen.getByRole("searchbox", { name: "Filter models" }), "zzz");
    expect(screen.getByText("No model matches the filter.")).toBeInTheDocument();
  });

  test("no filter with eight models or fewer", () => {
    renderList({ models: NINE.slice(0, 8) });
    expect(screen.queryByRole("searchbox", { name: "Filter models" })).not.toBeInTheDocument();
  });

  test("with filter off, no filter shows above nine models", () => {
    renderList({ models: NINE, filter: false });
    expect(screen.queryByRole("searchbox", { name: "Filter models" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("button")).toHaveLength(9);
  });

  test("an open row stays while the filter does not match it", async () => {
    const user = userEvent.setup();
    renderList({ models: NINE });
    await user.click(screen.getByRole("button", { name: /^Tern 9B/ }));
    await user.type(screen.getByRole("searchbox", { name: "Filter models" }), "heron");
    expect(screen.getByRole("button", { name: /^Tern 9B/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Body of Tern 9B")).toBeInTheDocument();
  });
});

// The fit label of each model of the list: a quiet fact, a status, or none.
const FITS: Record<string, string | null> = {
  "tern-9b": "fits",
  "heron-4b": "streams_from_disk",
  "plover-12b": "tight",
  "gannet-2b": "will_not_fit",
  "avocet-30b": "mystery_fit",
  "curlew-7b": null,
};
const fitOfTest = (model: Model): string | null => FITS[model.id] ?? null;

describe("ModelList fit labels", () => {
  test("shows Fits and Streams from disk as quiet facts at the end of the facts line", () => {
    renderList({ models: NINE, fitOf: fitOfTest });
    expect(screen.getByRole("button", { name: /^Tern 9B/ })).toHaveTextContent(/·\s*Fits$/);
    expect(screen.getByRole("button", { name: /^Heron 4B/ })).toHaveTextContent(/·\s*Streams from disk$/);
  });

  test("shows Tight and Will not fit as statuses in the badges", () => {
    renderList({ models: NINE, fitOf: fitOfTest });
    expect(screen.getByRole("button", { name: /^Plover 12B/ })).toHaveTextContent("Tight");
    expect(screen.getByRole("button", { name: /^Gannet 2B/ })).toHaveTextContent("Will not fit");
  });

  test("shows nothing for a model without a label, and not known for a label the page lacks", () => {
    renderList({ models: NINE, fitOf: fitOfTest });
    const none = screen.getByRole("button", { name: /^Curlew 7B/ });
    expect(none).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams|Not known/);
    expect(screen.getByRole("button", { name: /^Avocet 30B/ })).toHaveTextContent("Not known");
  });

  test("shows no label without fitOf", () => {
    renderList({ models: NINE });
    expect(screen.getByRole("button", { name: /^Gannet 2B/ })).not.toHaveTextContent(/Will not fit|Fits|Tight/);
  });
});
