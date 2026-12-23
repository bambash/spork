import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { InstanceQueued, ReplaceUnloadNotStarted } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { translate, type Translate } from "../../strings";
import { fakeInstance } from "../../test/fakeDaemon";
import { formatAmount } from "../../ui/format";
import type { Outgoing, WaitView, LoadWait } from "./loadWait";
import { LoadReply } from "./LoadReply";

const t: Translate = (key, vars) => translate(key, false, vars);

const model = { id: "demo-chat-2", name: "Demo Chat 2B" };
const draft: Outgoing = { text: "Hello", from: "draft" };
const exchange: Outgoing = { text: "Hello", from: "exchange" };

function waitOf(message: Outgoing = draft, instance: LoadWait["instance"] = null): LoadWait {
  return { key: 1, model, message, instance, started: false, seen: true, stopped: false, cancel: "none" };
}

/** Renders the place of the reply in a log, as the page does. */
function renderReply(
  wait: LoadWait,
  view: WaitView,
  instances: ReturnType<typeof fakeInstance>[] = [],
  onLoadAgain?: (() => void) | undefined,
) {
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ol>
          <LoadReply
            wait={wait}
            view={view}
            instances={instances}
            cancelError={null}
            cancelled={null}
            cancelling={false}
            onLoadAgain={onLoadAgain}
          />
        </ol>
      </PrefsProvider>
    </Router>,
  );
}

describe("LoadReply while the model is not ready", () => {
  test("says the state of a queued load with the count of the replies it waits for", () => {
    const old = fakeInstance({ id: "i-old", state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat", in_flight: 2 });
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadNotStarted },
    });
    renderReply(waitOf(draft, queued), { kind: "waiting", state: { kind: "waiting", action: "cancel", instance: queued, replies: 2, replaces: "Demo Chat 1B", locked: false, busy: false } }, [old, queued]);
    expect(
      screen.getByText(t("models.state.waiting.other", { count: formatAmount(2), model: "Demo Chat 1B" })),
    ).toBeInTheDocument();
  });

  test("says the state of a model that loads, and shows a progress bar without a value when the engine gives none", () => {
    const loading = fakeInstance({ id: "i-load", state: "loading", progress: null, model: "demo-chat-2", model_name: "Demo Chat 2B" });
    renderReply(waitOf(draft, loading), { kind: "waiting", state: { kind: "progress", action: "unload", instance: loading, replies: 0, replaces: null, locked: false, busy: false } }, [loading]);
    expect(screen.getByText(t("instance.state.loading"))).toBeInTheDocument();
    const bar = screen.getByRole("progressbar", { name: t("ticket.progress") });
    expect(bar).not.toHaveAttribute("value");
  });

  test("says that the reply waits when the model is ready", () => {
    const ready = fakeInstance({ id: "i-load", state: "ready", model: "demo-chat-2", model_name: "Demo Chat 2B" });
    renderReply(waitOf(draft, ready), { kind: "ready", instance: ready });
    expect(screen.getByText(t("chat.waiting"))).toBeInTheDocument();
  });

  test("says that the load was stopped, and what is loaded", () => {
    renderReply(waitOf(draft, null), { kind: "stopped", instance: null });
    expect(screen.getByText(t("chat.load.stopped"))).toBeInTheDocument();
    expect(screen.getByText(t("serve.instance.empty"))).toBeInTheDocument();
  });
});

describe("LoadReply after a failure", () => {
  test("shows the advice of the failure, the note on the old model, the details, and Open Models, and no Load again without a way to load", () => {
    const old = fakeInstance({ id: "i-old", state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" });
    const failed = fakeInstance({
      id: "i-load",
      state: "failed",
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
      failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadNotStarted },
    });
    renderReply(waitOf(draft, failed), { kind: "failed", instance: failed }, [old, failed]);
    expect(screen.getByText(t("models.load.stillLoaded", { model: "Demo Chat 1B" }))).toBeInTheDocument();
    expect(screen.getByText(t("serve.failed.load"))).toBeInTheDocument();
    expect(screen.getByText("Invented engine message.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: t("action.openModels") })).toHaveAttribute("href", "/models");
    expect(screen.queryByRole("button", { name: t("action.loadAgain") })).not.toBeInTheDocument();
  });

  test("says that the text is still in the message box for a draft, and not for Send again", () => {
    const failed = fakeInstance({ id: "i-load", state: "failed", model: "demo-chat-2", model_name: "Demo Chat 2B", failure: null });
    const kept = t("chat.load.kept");
    const { unmount } = renderReply(waitOf(draft, failed), { kind: "failed", instance: failed }, [failed]);
    expect(screen.getByText(kept)).toBeInTheDocument();
    unmount();
    renderReply(waitOf(exchange, failed), { kind: "failed", instance: failed }, [failed]);
    expect(screen.queryByText(kept)).not.toBeInTheDocument();
  });

  test("Load again calls back when the page can load", async () => {
    const failed = fakeInstance({
      id: "i-load",
      state: "failed",
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
      failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
    });
    const onLoadAgain = vi.fn();
    renderReply(waitOf(draft, failed), { kind: "failed", instance: failed }, [failed], onLoadAgain);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: t("action.loadAgain") }));
    expect(onLoadAgain).toHaveBeenCalledTimes(1);
  });
});
