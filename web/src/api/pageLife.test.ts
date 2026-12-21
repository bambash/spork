import { afterEach, describe, expect, test, vi } from "vitest";

import { signedInApi, type TestApi } from "../test/api";
import { settleUntil } from "../test/sessionEnv";
import { followPage, HIDDEN_CLOSE_MS, type PageDocument } from "./pageLife";

class FakeDocument extends EventTarget implements PageDocument {
  visibilityState: DocumentVisibilityState = "visible";
}

/** Makes a fake page and its stream, and follows it. */
function follow() {
  const page = new EventTarget();
  const doc = new FakeDocument();
  const stream = { pause: vi.fn(), resume: vi.fn() };
  const remove = followPage(stream, page, doc);
  const setVisibility = (state: DocumentVisibilityState): void => {
    doc.visibilityState = state;
    doc.dispatchEvent(new Event("visibilitychange"));
  };
  return { page, stream, remove, setVisibility };
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
});

describe("followPage", () => {
  test("pauses the stream on pagehide and resumes it on pageshow", () => {
    const { page, stream } = follow();
    page.dispatchEvent(new Event("pagehide"));
    expect(stream.pause).toHaveBeenCalledTimes(1);
    expect(stream.resume).not.toHaveBeenCalled();
    page.dispatchEvent(new Event("pageshow"));
    expect(stream.resume).toHaveBeenCalledTimes(1);
  });

  test("pauses the stream of a tab hidden for 30 seconds, and resumes it when the tab shows", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { stream, setVisibility } = follow();
    setVisibility("hidden");
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS - 1);
    expect(stream.pause).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(stream.pause).toHaveBeenCalledTimes(1);
    setVisibility("visible");
    expect(stream.resume).toHaveBeenCalledTimes(1);
  });

  test("closes the stream of a page that loads hidden", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const page = new EventTarget();
    const doc = new FakeDocument();
    doc.visibilityState = "hidden";
    const stream = { pause: vi.fn(), resume: vi.fn() };
    followPage(stream, page, doc);
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS - 1);
    expect(stream.pause).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(stream.pause).toHaveBeenCalledTimes(1);
  });

  test("a page that loads hidden and shows before the wait is up keeps its stream", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const page = new EventTarget();
    const doc = new FakeDocument();
    doc.visibilityState = "hidden";
    const stream = { pause: vi.fn(), resume: vi.fn() };
    followPage(stream, page, doc);
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS - 1000);
    doc.visibilityState = "visible";
    doc.dispatchEvent(new Event("visibilitychange"));
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS * 2);
    expect(stream.pause).not.toHaveBeenCalled();
    expect(stream.resume).toHaveBeenCalledTimes(1);
  });

  test("keeps the stream through a quick switch of tabs", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { stream, setVisibility } = follow();
    setVisibility("hidden");
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS - 1000);
    setVisibility("visible");
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS * 2);
    expect(stream.pause).not.toHaveBeenCalled();
  });

  test("does nothing after its removal", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { page, stream, remove, setVisibility } = follow();
    setVisibility("hidden");
    remove();
    vi.advanceTimersByTime(HIDDEN_CLOSE_MS * 2);
    page.dispatchEvent(new Event("pagehide"));
    page.dispatchEvent(new Event("pageshow"));
    setVisibility("visible");
    expect(stream.pause).not.toHaveBeenCalled();
    expect(stream.resume).not.toHaveBeenCalled();
  });
});

describe("the API of the page", () => {
  test("closes its stream on pagehide and opens it again on pageshow", async () => {
    current = await signedInApi();
    const { api, daemon } = current;
    expect(daemon.openStreams).toBe(1);

    window.dispatchEvent(new Event("pagehide"));
    await settleUntil(() => daemon.openStreams === 0);
    expect(api.stream.status()).toBe("off");

    window.dispatchEvent(new Event("pageshow"));
    await settleUntil(() => api.stream.status() === "open" && daemon.openStreams === 1);
  });
});
