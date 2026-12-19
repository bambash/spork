import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { keyFieldOf } from "./keys";

function apiError(detail: Record<string, unknown>): ApiError {
  return new ApiError(400, "key_name_invalid", "The name of a key must have 1 to 64 characters.", detail);
}

describe("keyFieldOf", () => {
  test("names the field of a key error", () => {
    expect(keyFieldOf(apiError({ field: "name" }))).toBe("name");
    expect(keyFieldOf(apiError({ field: "scope" }))).toBe("scope");
  });

  test("gives null for another field, for no field and for a foreign error", () => {
    expect(keyFieldOf(apiError({ field: "host" }))).toBeNull();
    expect(keyFieldOf(apiError({}))).toBeNull();
    expect(keyFieldOf(new Error("disk is gone"))).toBeNull();
  });
});
