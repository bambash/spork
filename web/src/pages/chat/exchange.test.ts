import { describe, expect, test } from "vitest";

import { historyOf, type Exchange } from "./exchange";

function exchange(overrides: Partial<Exchange> & Pick<Exchange, "id" | "prompt">): Exchange {
  return {
    modelName: "Demo Chat",
    thinking: "",
    text: "",
    outcome: { kind: "done", finishReason: "stop", speed: null },
    ...overrides,
  };
}

describe("historyOf", () => {
  test("pairs each user message with its reply, then adds the next message", () => {
    const exchanges = [
      exchange({ id: 0, prompt: "Hello", text: "Hi there." }),
      exchange({ id: 1, prompt: "Again", text: "Fine." }),
    ];
    expect(historyOf(exchanges, "Last")).toEqual([
      { role: "user", content: "Hello" },
      { role: "assistant", content: "Hi there." },
      { role: "user", content: "Again" },
      { role: "assistant", content: "Fine." },
      { role: "user", content: "Last" },
    ]);
  });

  test("leaves out a streaming exchange and one without reply text", () => {
    const exchanges = [
      exchange({ id: 0, prompt: "Hello", text: "Hi." }),
      exchange({ id: 1, prompt: "Unanswered", text: "", outcome: { kind: "stopped" } }),
      exchange({ id: 2, prompt: "Live", text: "Partial", outcome: "streaming" }),
    ];
    expect(historyOf(exchanges, "Next")).toEqual([
      { role: "user", content: "Hello" },
      { role: "assistant", content: "Hi." },
      { role: "user", content: "Next" },
    ]);
  });

  test("sends no thinking, from the field or from a think block", () => {
    const exchanges = [
      exchange({ id: 0, prompt: "Hello", thinking: "Field thought.", text: "<think>Block thought.</think>\n\nHi." }),
    ];
    const messages = historyOf(exchanges, "Next");
    expect(messages).toEqual([
      { role: "user", content: "Hello" },
      { role: "assistant", content: "Hi." },
      { role: "user", content: "Next" },
    ]);
    expect(JSON.stringify(messages)).not.toContain("thought");
  });

  test("an exchange without a prompt gives the assistant message only", () => {
    const exchanges = [exchange({ id: 0, prompt: "", text: "Reply alone." })];
    expect(historyOf(exchanges, "Next")).toEqual([
      { role: "assistant", content: "Reply alone." },
      { role: "user", content: "Next" },
    ]);
  });
});
