import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { FailureStopFailed, type Instance } from "../../api/types.gen";
import { useFleet } from "../serve/fleet";
import { translate, type Translate } from "../../strings";
import { ModelPicker, pickerRows, type PickerInput } from "./ModelPicker";

const t: Translate = (key, vars) => translate(key, true, vars);

const modelA = { ...fakeModel, id: "alpha", name: "Alpha 1B", engine: "fake", size_bytes: 6_543_000_000 };
const modelB = { ...fakeModel, id: "bravo", name: "Bravo 3B", engine: "fake", size_bytes: 2_000_000_000 };
const alpha = fakeInstance({ id: "i-alpha", state: "ready", model: "alpha", served_name: "alpha", model_name: "Alpha 1B" });

/** The input of the rows, with nothing loaded, nothing read and no label. A test changes what it needs. */
function input(extra: Partial<PickerInput> = {}): PickerInput {
  return {
    models: [modelA, modelB],
    instances: [],
    pending: null,
    chosenId: null,
    labels: new Map(),
    engines: undefined,
    converting: new Set(),
    ...extra,
  };
}

describe("pickerRows", () => {
  test("the loaded model leads with its badge, and the other models load when the message is sent", () => {
    const view = pickerRows(t, input({ instances: [alpha], chosenId: "alpha" }));
    expect(view.rows.map((row) => row.id)).toEqual(["alpha", "bravo"]);
    expect(view.rows[0]).toMatchObject({ badge: "Loaded", chosen: true, load: null, blocked: null });
    expect(view.rows[1]).toMatchObject({ badge: null, chosen: false, load: modelB, blocked: null });
    expect(view.line).toBe("The other models load when you send. Alpha 1B is unloaded first.");
  });

  test("with nothing loaded, the line says that the models load when the message is sent, and no row has a badge", () => {
    const view = pickerRows(t, input());
    expect(view.rows.every((row) => row.badge === null)).toBe(true);
    expect(view.rows.every((row) => row.load !== null)).toBe(true);
    expect(view.line).toBe("The models load when you send.");
  });

  test("the size and the fit label are the facts of a row", () => {
    const view = pickerRows(t, input({ labels: new Map([["alpha", "fits"]]) }));
    expect(view.rows[0]?.facts).toHaveLength(2);
    expect(view.rows[0]?.facts[0]).toMatch(/^6\.1\s*GB$/);
    expect(view.rows[0]?.facts[1]).toBe("Fits");
    expect(view.rows[1]?.facts).toHaveLength(1);
    expect(view.rows[1]?.facts[0]).toMatch(/^1\.9\s*GB$/);
  });

  test("a model that does not fit cannot be chosen, and the row gives the reason", () => {
    const view = pickerRows(t, input({ labels: new Map([["bravo", "will_not_fit"]]) }));
    expect(view.rows[1]).toMatchObject({
      blocked: "It does not fit in the free memory or disk space of this machine with its settings.",
      load: modelB,
    });
    expect(view.rows[0]?.blocked).toBeNull();
  });

  test("a model that the daemon marks unsupported cannot be chosen, with the daemon's message", () => {
    const unsupported = {
      ...modelB,
      unsupported: { code: "model_unsupported", message: "This model needs a newer engine.", engine_version: "0.9.0" },
    };
    const view = pickerRows(t, input({ models: [modelA, unsupported] }));
    expect(view.rows[1]?.blocked).toBe("This model needs a newer engine.");
  });

  test("a model whose engine is not working cannot be chosen, and the row names the engine", () => {
    const view = pickerRows(t, input({ engines: new Map([["fake", { state: "failed", name: "Fake engine" }]]) }));
    expect(view.rows.map((row) => row.blocked)).toEqual([
      "Fake engine is not ready on this machine. Set it up on the Engines tab of the Models page.",
      "Fake engine is not ready on this machine. Set it up on the Engines tab of the Models page.",
    ]);
  });

  test("an engine that is not read blocks no row", () => {
    const view = pickerRows(t, input({ engines: undefined }));
    expect(view.rows.every((row) => row.blocked === null)).toBe(true);
  });

  test("a load that runs leads the list, and locks every other row with the reason", () => {
    const queued = fakeInstance({
      id: "i-queued",
      state: "queued",
      model: "bravo",
      served_name: "bravo",
      model_name: "Bravo 3B",
      replaces: { instance: "i-alpha", model: "alpha", model_name: "Alpha 1B", unload: "not_started" },
    });
    const view = pickerRows(t, input({ instances: [alpha, queued], chosenId: "bravo" }));
    expect(view.rows.map((row) => row.id)).toEqual(["bravo", "alpha"]);
    expect(view.rows[0]).toMatchObject({ blocked: null, locked: false, chosen: true, load: null });
    expect(view.rows[1]).toMatchObject({ blocked: "Another model is loading or unloading. Wait until it ends.", locked: true });
    expect(view.line).toBe("Another model is loading or unloading. Wait until it ends.");
  });

  test("a model being converted is off with its reason", () => {
    const view = pickerRows(t, input({ converting: new Set(["bravo"]) }));
    expect(view.rows[1]?.blocked).toBe("This model is being converted. It can be chosen when the conversion ends.");
    expect(view.rows[0]?.blocked).toBeNull();
  });

  test("a model whose unload is not confirmed cannot be chosen, and says so", () => {
    const stuck = fakeInstance({
      id: "i-stuck",
      state: "stopped",
      model: "bravo",
      served_name: "bravo",
      model_name: "Bravo 3B",
      failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    const view = pickerRows(t, input({ instances: [stuck] }));
    expect(view.rows.find((row) => row.id === "bravo")).toMatchObject({ load: null, blocked: "Unload not confirmed" });
  });

  test("a model whose unload is not confirmed comes before the other models", () => {
    const stuck = fakeInstance({
      id: "i-stuck",
      state: "stopped",
      model: "alpha",
      served_name: "alpha",
      model_name: "Alpha 1B",
      failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    // The daemon lists Bravo first: the row of the unconfirmed model still comes before it.
    const view = pickerRows(t, input({ models: [modelB, modelA], instances: [stuck] }));
    expect(view.rows.map((row) => row.id)).toEqual(["alpha", "bravo"]);
  });

  test("an instance whose model the list lacks is still a row, with its own name", () => {
    const view = pickerRows(t, input({ models: undefined, instances: [alpha] }));
    expect(view.rows).toHaveLength(1);
    expect(view.rows[0]).toMatchObject({ id: "alpha", name: "Alpha 1B", badge: "Loaded", load: null });
  });
});

/** The page's test state, closed at the end of each test. */
let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the picker signed in to the daemon, in a menu as the box has it. */
/** The picker reading the instances of the fleet, so a change of the daemon reaches it. */
function FleetPicker() {
  const fleet = useFleet();
  return <ModelPicker instances={fleet.data?.instances ?? []} pending={null} chosenId={null} onChoose={vi.fn()} />;
}

async function renderFleetPicker(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <div role="menu" aria-label="Model" tabIndex={-1}>
            <FleetPicker />
          </div>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

async function renderPicker(daemon: FakeDaemon, onChoose = vi.fn()) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <div role="menu" aria-label="Model" tabIndex={-1}>
            <ModelPicker instances={daemon.instances} pending={null} chosenId={null} onChoose={onChoose} />
          </div>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

describe("ModelPicker", () => {
  test("the first row takes the focus when the rows arrive while the menu has it", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    daemon.models = [modelA, modelB];
    await renderPicker(daemon);

    const first = await screen.findByRole("menuitemradio", { name: "Alpha 1B" });
    await waitFor(() => expect(first).toHaveFocus());
  });

  test("the arrows reach the link to Models, which goes to Models", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [alpha];
    daemon.models = [modelA, modelB];
    await renderPicker(daemon);
    const user = userEvent.setup();

    const link = await screen.findByRole("menuitem", { name: "Open Models" });
    expect(link).toHaveAttribute("href", "/models");
    screen.getByRole("menuitemradio", { name: "Alpha 1B" }).focus();
    await user.keyboard("{End}");
    expect(link).toHaveFocus();
  });

  test("a failed read of the models says so, and the loaded model is still a row", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [alpha];
    daemon.refuseModelRead = { status: 503, code: "not_available", message: "The models are not read." };
    await renderPicker(daemon);

    expect(await screen.findByText("Spork could not read the models. The loaded model is still shown.")).toBeInTheDocument();
    expect(screen.getByRole("menuitemradio", { name: "Alpha 1B" })).toBeInTheDocument();
  });

  test("a row that cannot be chosen is off, and a press on it chooses nothing", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    daemon.models = [modelA, modelB];
    daemon.fitList = {
      models: [{ model: "bravo", label: "will_not_fit", unavailable: null }],
      truncated: false,
      basis: null,
    };
    const onChoose = vi.fn();
    await renderPicker(daemon, onChoose);
    const user = userEvent.setup();

    const big = await screen.findByRole("menuitemradio", { name: "Bravo 3B" });
    await waitFor(() => expect(big).toHaveAttribute("aria-disabled", "true"));
    expect(big).toHaveAccessibleDescription(/It does not fit in the free memory or disk space/);
    await user.click(big);
    expect(onChoose).not.toHaveBeenCalled();
  });

  describe("a stuck unload", () => {
    const stuck = fakeInstance({
      id: "i-stuck",
      state: "stopped",
      model: "ghost",
      served_name: "ghost",
      model_name: "Ghost 1B",
      failure: { class: "", code: FailureStopFailed, message: "The engine did not stop.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });

    test("shows its line and Unload again, also when the list lacks the model", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      expect(
        await screen.findByText("Spork could not confirm that the engine of Ghost 1B has ended, so it loads no model."),
      ).toBeInTheDocument();
      expect(screen.getByRole("menuitem", { name: "Unload Ghost 1B again" })).toBeInTheDocument();
    });

    test("a press on Unload again sends one DELETE for the instance", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      const user = userEvent.setup();
      await user.click(await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" }));
      await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
    });

    test("comes first in the list, above every row", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      const button = await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" });
      const line = screen.getByText("Spork could not confirm that the engine of Ghost 1B has ended, so it loads no model.");
      const alpha = await screen.findByRole("menuitemradio", { name: "Alpha 1B" });
      // The line precedes the button, the button precedes every row: the reason and the way out stand first.
      expect(line.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(button.compareDocumentPosition(alpha) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(alpha).toHaveAttribute("aria-describedby", expect.stringContaining(line.id));
    });

    test("no row repeats the sentence that sends the person to the Models page", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" });
      await screen.findByRole("menuitemradio", { name: "Alpha 1B" });
      for (const row of screen.getAllByRole("menuitemradio")) {
        expect(row).toHaveAttribute("aria-disabled", "true");
        expect(row.textContent).not.toContain("Models page");
        expect(row.textContent).toContain(t("chat.model.unloadFirstRow"));
      }
    });

    test("the list opens on the button, and the first Down reaches the first row", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      const user = userEvent.setup();
      const button = await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" });
      await waitFor(() => expect(button).toHaveFocus());
      await user.keyboard("{ArrowDown}");
      expect(screen.getByRole("menuitemradio", { name: "Alpha 1B" })).toHaveFocus();
    });

    test("Up from the first row goes back to the button, and Home reaches it", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      const user = userEvent.setup();
      const button = await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" });
      await waitFor(() => expect(button).toHaveFocus());
      await user.keyboard("{ArrowDown}{ArrowUp}");
      expect(button).toHaveFocus();
      await user.keyboard("{End}{Home}");
      expect(button).toHaveFocus();
    });

    test("while the stop is tried again, the list says so and sends no request", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [{ ...stuck, stop_unconfirmed: { retrying: true, message: "The engine did not stop." } }];
      daemon.models = [modelA, modelB];
      await renderPicker(daemon);
      expect(await screen.findByText("Spork tries the unload again.")).toBeInTheDocument();
      const button = screen.getByRole("menuitem", { name: "Unload Ghost 1B again" });
      expect(button).toHaveAttribute("aria-busy", "true");
      const user = userEvent.setup();
      await user.click(button);
      expect(daemon.stops).toEqual([]);
    });

    test("a refused stop shows the daemon's message", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      daemon.refuseUnload = { status: 500, code: "internal", message: "Invented refusal." };
      await renderPicker(daemon);
      const user = userEvent.setup();
      await user.click(await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" }));
      expect(await screen.findByRole("status")).toHaveTextContent("Invented refusal.");
    });

    test("after the stop is confirmed, the focus stays in the list, on the first row", async () => {
      const daemon = new FakeDaemon();
      daemon.instances = [stuck];
      daemon.models = [modelA, modelB];
      await renderFleetPicker(daemon);
      const user = userEvent.setup();
      await user.click(await screen.findByRole("menuitem", { name: "Unload Ghost 1B again" }));
      await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
      // The daemon confirms the stop: the field goes, and the list reads the instance again.
      act(() => {
        const cleared: Instance = { ...stuck, failure: null };
        delete cleared.stop_unconfirmed;
        daemon.instances[0] = cleared;
        daemon.updateInstance("i-stuck", {});
      });
      await waitFor(() => expect(screen.queryByRole("menuitem", { name: "Unload Ghost 1B again" })).not.toBeInTheDocument());
      expect(screen.getByRole("menuitemradio", { name: "Alpha 1B" })).toHaveFocus();
    });
  });
});
