import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";

import { FAVORITES_KEY, FAVORITES_MAX, readFavorites, toggledFavorites, useFavorites } from "./favorites";

afterEach(() => {
  window.localStorage.clear();
  vi.restoreAllMocks();
});

describe("the favorites of this browser", () => {
  test("toggle adds an ID, toggles it off again, and keeps only IDs", () => {
    const { result } = renderHook(() => useFavorites());
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    expect(result.current.ids.has("gguf-tern-9b-0a1b2c3d")).toBe(true);
    expect(window.localStorage.getItem(FAVORITES_KEY)).toBe(JSON.stringify(["gguf-tern-9b-0a1b2c3d"]));
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    expect(result.current.ids.size).toBe(0);
  });

  test("a new render reads the list that the last one wrote", () => {
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify(["basalt-plover-3b-1a2b3c4d"]));
    const { result } = renderHook(() => useFavorites());
    expect([...result.current.ids]).toEqual(["basalt-plover-3b-1a2b3c4d"]);
  });

  test("a storage event from another tab is followed", () => {
    const { result } = renderHook(() => useFavorites());
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify(["gguf-tern-9b-0a1b2c3d"]));
    act(() => {
      window.dispatchEvent(new StorageEvent("storage", { key: FAVORITES_KEY }));
    });
    expect(result.current.ids.has("gguf-tern-9b-0a1b2c3d")).toBe(true);
  });

  test("a value that cannot be read is an empty list, and nothing throws", () => {
    for (const raw of ["not json", '{"a":1}', '[1,2]', '["ok", 3]']) {
      window.localStorage.setItem(FAVORITES_KEY, raw);
      expect(readFavorites(), raw).toEqual([]);
    }
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify(["gguf-tern-9b-0a1b2c3d"]));
    expect(readFavorites()).toEqual(["gguf-tern-9b-0a1b2c3d"]);
  });

  test("a storage that throws is an empty list, and the toggle still works in memory", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    const { result } = renderHook(() => useFavorites());
    expect(result.current.ids.size).toBe(0);
    expect(() => act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"))).not.toThrow();
    expect(result.current.ids.has("gguf-tern-9b-0a1b2c3d")).toBe(true);
  });

  test("with a storage that reads and writes throw, a second press takes the star off, and two stars stay on", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    const { result } = renderHook(() => useFavorites());
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    expect(result.current.ids.size).toBe(0);
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    act(() => result.current.toggle("basalt-plover-3b-1a2b3c4d"));
    expect([...result.current.ids].sort()).toEqual(["basalt-plover-3b-1a2b3c4d", "gguf-tern-9b-0a1b2c3d"]);
  });

  test("with a write that throws only (a full quota), two marks both stay on", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    const { result } = renderHook(() => useFavorites());
    act(() => result.current.toggle("gguf-tern-9b-0a1b2c3d"));
    act(() => result.current.toggle("basalt-plover-3b-1a2b3c4d"));
    expect([...result.current.ids].sort()).toEqual(["basalt-plover-3b-1a2b3c4d", "gguf-tern-9b-0a1b2c3d"]);
  });

  test("an ID of a model that no longer exists is dropped at the next write", () => {
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify(["gone-0a1b", "gguf-tern-9b-0a1b2c3d"]));
    const known = ["gguf-tern-9b-0a1b2c3d", "basalt-plover-3b-1a2b3c4d"];
    const { result } = renderHook(() => useFavorites(known));
    act(() => result.current.toggle("basalt-plover-3b-1a2b3c4d"));
    expect(JSON.parse(window.localStorage.getItem(FAVORITES_KEY) ?? "[]")).toEqual([
      "gguf-tern-9b-0a1b2c3d",
      "basalt-plover-3b-1a2b3c4d",
    ]);
  });

  test("the list keeps at most 512 IDs, and the newest one stays", () => {
    const full = Array.from({ length: FAVORITES_MAX }, (_, i) => `m-${i}`);
    const next = toggledFavorites(full, "m-new", undefined);
    expect(next).toHaveLength(FAVORITES_MAX);
    expect(next.at(-1)).toBe("m-new");
    expect(next).not.toContain("m-0");
  });
});
