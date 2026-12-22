import { describe, expect, test, vi } from "vitest";

import type { TopicListener } from "./events";
import { createQueryClient, linkTopics, queryKeys, topicQueries } from "./queries";

/** A stand-in for the stream that the test drives by hand. */
function fakeStream() {
  const topics = new Map<string, TopicListener>();
  let missed: (() => void) | null = null;
  return {
    subscribe: (topic: string, listener: TopicListener) => {
      topics.set(topic, listener);
      return () => topics.delete(topic);
    },
    onMissed: (listener: () => void) => {
      missed = listener;
      return () => {
        missed = null;
      };
    },
    emit: (topic: string) => topics.get(topic)?.({ topic, time: "2026-01-01T00:00:00Z", data: null }),
    miss: () => missed?.(),
    topics,
  };
}

describe("linkTopics", () => {
  test("marks the queries of a topic stale, and no others", () => {
    const stream = fakeStream();
    const invalidateQueries = vi.fn(() => Promise.resolve());
    linkTopics(stream, { invalidateQueries }, { "fleet.instance": [["fleet"], ["meta"]], jobs: [["jobs"]] });

    stream.emit("fleet.instance");
    expect(invalidateQueries.mock.calls).toEqual([[{ queryKey: ["fleet"] }], [{ queryKey: ["meta"] }]]);
  });

  test("marks every query stale when events were missed", () => {
    const stream = fakeStream();
    const invalidateQueries = vi.fn(() => Promise.resolve());
    linkTopics(stream, { invalidateQueries }, {});
    stream.miss();
    expect(invalidateQueries).toHaveBeenCalledWith();
  });

  test("stops listening when it is removed", () => {
    const stream = fakeStream();
    const invalidateQueries = vi.fn(() => Promise.resolve());
    const remove = linkTopics(stream, { invalidateQueries }, { jobs: [["jobs"]] });
    remove();
    stream.emit("jobs");
    stream.miss();
    expect(invalidateQueries).not.toHaveBeenCalled();
  });
});

describe("the fleet topic", () => {
  test("marks the fleet, its logs and the facts of the models stale on fleet.instance, and no other query", () => {
    const stream = fakeStream();
    const invalidateQueries = vi.fn(() => Promise.resolve());
    linkTopics(stream, { invalidateQueries });
    stream.emit("fleet.instance");
    expect(invalidateQueries.mock.calls).toEqual([
      [{ queryKey: ["fleet"] }],
      [{ queryKey: ["fleet.log"] }],
      [{ queryKey: ["models.facts"] }],
    ]);
  });
});

describe("the chats topic", () => {
  test("marks the conversations and the chat setting stale on chats, and no other query", () => {
    const stream = fakeStream();
    const invalidateQueries = vi.fn(() => Promise.resolve());
    linkTopics(stream, { invalidateQueries });
    stream.emit("chats");
    expect(invalidateQueries.mock.calls).toEqual([[{ queryKey: ["chats"] }], [{ queryKey: ["settings.chat"] }]]);
  });
});

describe("the query client", () => {
  test("sends no request twice and does not wait for the browser to be online", () => {
    const options = createQueryClient().getDefaultOptions();
    expect(options.queries?.retry).toBe(false);
    expect(options.mutations?.retry).toBe(false);
    expect(options.queries?.networkMode).toBe("always");
    expect(options.mutations?.networkMode).toBe("always");
  });

  test("has keys that name routes, and a table whose keys are all known", () => {
    const known = new Set(Object.values(queryKeys).map((key) => JSON.stringify(key)));
    for (const keys of Object.values(topicQueries)) {
      for (const key of keys) {
        expect(known.has(JSON.stringify(key))).toBe(true);
      }
    }
    for (const key of Object.values(queryKeys)) {
      expect(key.every((part) => typeof part === "string" && /^[a-z.]+$/.test(part))).toBe(true);
    }
  });
});
