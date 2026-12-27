import { describe, expect, it } from "vitest";

import { returnAddress } from "./return-address";

describe("where somebody is sent back to after signing in", () => {
  it.each(["/", "/invite/abc", "/rooms/1?message=2#three"])("follows %s", (next) => {
    expect(returnAddress(next)).toBe(next);
  });

  it.each([
    undefined,
    null,
    "",
    ["/rooms/1"],
    "rooms/1",
    "https://evil.example",
    "//evil.example",
    "/\\evil.example",
    "/\t/evil.example",
    "/.//evil.example",
    "javascript:alert(1)",
  ])("does not follow %j", (next) => {
    expect(returnAddress(next)).toBeUndefined();
  });
});
