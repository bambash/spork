import { describe, expect, test } from "vitest";

import type { ConversationSummary } from "../../api/types.gen";
import { dayGroups, filterChats } from "./conversations";

// A conversation changed at the local time. The text is the ISO time of the machine's clock.
function chat(id: string, at: Date): ConversationSummary {
  return { id, title: id, model: "", created_at: at.toISOString(), updated_at: at.toISOString(), revision: 1 };
}

// The clock of the tests: 15 January 2026, noon, local time.
const now = new Date(2026, 0, 15, 12).getTime();

describe("dayGroups", () => {
  test("groups today, yesterday and an older day, in the order of the list", () => {
    const groups = dayGroups(
      [
        chat("a", new Date(2026, 0, 15, 9)),
        chat("b", new Date(2026, 0, 14, 22)),
        chat("c", new Date(2026, 0, 15, 8)),
        chat("d", new Date(2026, 0, 3, 10)),
      ],
      now,
    );
    expect(groups.map((group) => [group.day, group.chats.map((item) => item.id)])).toEqual([
      ["today", ["a", "c"]],
      ["yesterday", ["b"]],
      ["date", ["d"]],
    ]);
    expect(groups[2]?.date).toEqual(new Date(2026, 0, 3));
  });

  test("counts local midnight as the start of its day", () => {
    const groups = dayGroups([chat("a", new Date(2026, 0, 15, 0, 0, 0)), chat("b", new Date(2026, 0, 14, 23, 59, 59))], now);
    expect(groups.map((group) => group.day)).toEqual(["today", "yesterday"]);
  });

  test("counts a time after now as today", () => {
    const groups = dayGroups([chat("a", new Date(2026, 0, 16, 1))], now);
    expect(groups).toHaveLength(1);
    expect(groups[0]?.day).toBe("today");
  });

  test("puts a time that does not read in an undated group", () => {
    const groups = dayGroups([{ ...chat("a", new Date(2026, 0, 15)), updated_at: "not a time" }], now);
    expect(groups[0]).toMatchObject({ key: "undated", day: "undated" });
  });

  test("gives no groups for no conversation", () => {
    expect(dayGroups([], now)).toEqual([]);
  });
});

describe("filterChats", () => {
  const titled = (id: string, title: string): ConversationSummary => ({ ...chat(id, new Date(now)), title });
  const chats = [titled("a", "Soup recipe"), titled("b", "Travel PLAN"), titled("c", "Soup for guests")];

  test.each<[string, string[]]>([
    ["", ["a", "b", "c"]],
    ["   ", ["a", "b", "c"]],
    ["soup", ["a", "c"]],
    ["SOUP", ["a", "c"]],
    ["  plan ", ["b"]],
    ["zzz", []],
  ])("the text %j keeps the titles that hold it, in the order of the list", (text, ids) => {
    expect(filterChats(chats, text).map((item) => item.id)).toEqual(ids);
  });
});
