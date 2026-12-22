import { describe, expect, test } from "vitest";

import type { Conversation } from "../../api/types.gen";
import type { ChatOutcome } from "./chatStream";
import type { Exchange } from "./exchange";
import { cleanTitle, exchangesOf, isConversationId, messagesOf, modelOf, titleOf, titleProblem } from "./stored";

function exchange(overrides: Partial<Exchange> & Pick<Exchange, "id" | "prompt">): Exchange {
  return { modelName: "Demo Chat", thinking: "", text: "", outcome: { kind: "stopped" }, ...overrides };
}

function conversation(messages: Conversation["messages"], model = "Demo Chat"): Conversation {
  return {
    id: "c-0000000000000001",
    title: "Hello",
    model,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    revision: 1,
    settings: { instructions: "", temperature: null, max_tokens: null, thinking_off: false },
    messages,
  };
}

// The part of an exchange that a reload must keep.
function kept(item: Exchange) {
  return {
    prompt: item.prompt,
    text: item.text,
    thinking: item.thinking,
    outcome: item.outcome === "streaming" ? "streaming" : item.outcome.kind,
  };
}

describe("the round trip of the stored messages", () => {
  test.each<[string, ChatOutcome, string]>([
    ["a done reply", { kind: "done", finishReason: "stop", speed: 12 }, "done"],
    ["a reply that reached its length", { kind: "done", finishReason: "length", speed: null }, "length"],
    ["a stopped reply", { kind: "stopped" }, "stopped"],
    ["a cut reply", { kind: "cut" }, "cut"],
    ["a failed reply", { kind: "failed", error: new Error("x") }, "failed"],
  ])("keeps the text, the thinking and the ending of %s", (_name, outcome, ended) => {
    const original = exchange({ id: 0, prompt: "Hi", text: "Hello <think>x</think>", thinking: "Own field", outcome });
    const [user, reply] = messagesOf([original]);
    expect(user).toEqual({ role: "user", content: "Hi", thinking: "", ended: "" });
    expect(reply).toEqual({ role: "assistant", content: "Hello <think>x</think>", thinking: "Own field", ended });

    const [back] = exchangesOf(conversation([user!, reply!]), 0);
    expect(back).toBeDefined();
    expect(kept(back!)).toEqual(kept(original));
    expect(back?.restored).toBe(true);
  });

  test("a reply stopped before its first word is stored as its prompt alone, and reads back the same", () => {
    const original = exchange({ id: 0, prompt: "Hi", outcome: { kind: "stopped" } });
    const messages = messagesOf([original]);
    expect(messages).toEqual([{ role: "user", content: "Hi", thinking: "", ended: "" }]);
    const back = exchangesOf(conversation(messages), 0);
    expect(back).toHaveLength(1);
    expect(kept(back[0]!)).toEqual(kept(original));
  });

  test("a stopped reply with thinking only is stored", () => {
    const original = exchange({ id: 0, prompt: "Hi", thinking: "Hm", text: "", outcome: { kind: "stopped" } });
    const messages = messagesOf([original]);
    expect(messages).toHaveLength(2);
    expect(messages[1]).toMatchObject({ role: "assistant", thinking: "Hm", ended: "stopped" });
  });

  test.each<[string, ChatOutcome]>([
    ["a failed reply", { kind: "failed", error: new Error("x") }],
    ["a cut reply", { kind: "cut" }],
  ])("an empty reply of %s is stored", (_name, outcome) => {
    const messages = messagesOf([exchange({ id: 0, prompt: "Hi", text: "", outcome })]);
    expect(messages).toHaveLength(2);
    expect(messages[1]).toMatchObject({ role: "assistant", content: "" });
  });

  test("an empty stopped reply without a prompt stores the same list again", () => {
    const messages = [{ role: "assistant", content: "", thinking: "", ended: "stopped" }];
    const [back] = exchangesOf(conversation(messages), 0);
    expect(messagesOf([back!])).toEqual(messages);
  });

  test("does not store the reply that still streams, only its prompt", () => {
    const streaming = exchange({ id: 0, prompt: "Hi", outcome: "streaming" });
    expect(messagesOf([streaming])).toEqual([{ role: "user", content: "Hi", thinking: "", ended: "" }]);
  });

  test("a user message without a reply becomes a stopped exchange without text", () => {
    const [back] = exchangesOf(conversation([{ role: "user", content: "Hi", thinking: "", ended: "" }]), 4);
    expect(back).toMatchObject({ id: 4, prompt: "Hi", text: "", outcome: { kind: "stopped" } });
  });

  test("a reply without a user message gets an empty prompt, and stores the same list again", () => {
    const messages = [{ role: "assistant", content: "Hello", thinking: "", ended: "done" }];
    const [back] = exchangesOf(conversation(messages), 0);
    expect(back?.prompt).toBe("");
    expect(messagesOf([back!])).toEqual(messages);
  });

  test("only the last reply has the model of the conversation", () => {
    const messages = [
      { role: "user", content: "One", thinking: "", ended: "" },
      { role: "assistant", content: "A", thinking: "", ended: "done" },
      { role: "user", content: "Two", thinking: "", ended: "" },
      { role: "assistant", content: "B", thinking: "", ended: "done" },
    ];
    const back = exchangesOf(conversation(messages, "Demo Chat"), 0);
    expect(back.map((item) => item.modelName)).toEqual(["", "Demo Chat"]);
  });

  test("a stored message of an unknown ending reads as done", () => {
    const [back] = exchangesOf(conversation([{ role: "assistant", content: "A", thinking: "", ended: "odd" }]), 0);
    expect(back?.outcome).toEqual({ kind: "done", finishReason: null, speed: null });
  });
});

describe("modelOf", () => {
  test("gives the model of the last reply that has one, and skips a streaming one", () => {
    const exchanges = [
      exchange({ id: 0, prompt: "A", modelName: "First", outcome: { kind: "done", finishReason: null, speed: null } }),
      exchange({ id: 1, prompt: "B", modelName: "Second", outcome: "streaming" }),
    ];
    expect(modelOf(exchanges)).toBe("First");
    expect(modelOf([])).toBe("");
  });

  test("skips a reply that stopped before its first word", () => {
    const exchanges = [
      exchange({ id: 0, prompt: "A", modelName: "First", outcome: { kind: "done", finishReason: null, speed: null } }),
      exchange({ id: 1, prompt: "B", modelName: "Second", outcome: { kind: "stopped" } }),
    ];
    expect(modelOf(exchanges)).toBe("First");
  });
});

describe("titleOf", () => {
  test("joins lines and drops control characters", () => {
    expect(titleOf("Make\na\tsoup\u0007 now", "Untitled")).toBe("Make a soup now");
  });

  test("gives the fallback for a message without text", () => {
    expect(titleOf("  \n ", "Conversation without a title")).toBe("Conversation without a title");
  });

  test("keeps a short title whole", () => {
    expect(titleOf("Short question", "Untitled")).toBe("Short question");
  });

  test("cuts a long title at a word, with a mark, at 60 characters", () => {
    const title = titleOf("alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi omicron", "x");
    expect(title).toBe("alpha beta gamma delta epsilon zeta eta theta iota kappa…");
    expect(Array.from(title)).toHaveLength(57);
  });

  test("cuts a word that starts after the first half at the character limit", () => {
    const long = "a".repeat(80);
    expect(titleOf(long, "x")).toBe(`${"a".repeat(59)}…`);
  });

  test("does not split an emoji", () => {
    const long = `${"x".repeat(58)}${"😀".repeat(3)}`;
    const title = titleOf(long, "x");
    // 59 characters, the last of them one whole emoji, and the mark.
    expect(Array.from(title)).toHaveLength(60);
    expect(title).toBe(`${"x".repeat(58)}😀…`);
  });
});

describe("isConversationId", () => {
  test("accepts the form of the daemon and no other", () => {
    expect(isConversationId("c-0123456789abcdef")).toBe(true);
    expect(isConversationId("c-0123456789ABCDEF")).toBe(false);
    expect(isConversationId("c-123")).toBe(false);
    expect(isConversationId("x-0123456789abcdef")).toBe(false);
  });
});

describe("a typed title", () => {
  test.each<[string, string, string | null]>([
    ["Soup recipe", "Soup recipe", null],
    ["  Soup\trecipe\n", "Soup recipe", null],
    ["Soup\u0007recipe", "Soup recipe", null],
    ["", "", "empty"],
    ["   ", "", "empty"],
    ["a".repeat(200), "a".repeat(200), null],
    ["a".repeat(201), "a".repeat(201), "tooLong"],
    ["😀".repeat(200), "😀".repeat(200), null],
    ["😀".repeat(201), "😀".repeat(201), "tooLong"],
  ])("%j is cleaned to %j and has the problem %s", (typed, cleaned, problem) => {
    expect(cleanTitle(typed)).toBe(cleaned);
    expect(titleProblem(cleanTitle(typed))).toBe(problem);
  });
});
