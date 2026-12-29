import { describe, expect, it } from "vitest";

import { crashDetails, crashOf } from "./crash";

describe("which errors leave a part undrawn", () => {
  const vue = (kind: number | string) => `https://vuejs.org/error-reference/#runtime-${kind}`;

  it("is those of setting up, drawing and updating, in either build of Vue", () => {
    for (const info of [vue(0), vue(1), vue(15), "setup function", "render function"])
      expect(crashOf(info), info).toBe("part");
    for (const info of [vue(13), "async component loader"]) expect(crashOf(info)).toBe("file");
  });

  it("is not those of a click, a watcher, a hook or a directive", () => {
    for (const info of [vue(2), vue(3), vue(5), vue(6), vue(8), vue(12), vue(14), vue("m")])
      expect(crashOf(info), info).toBeNull();
    for (const info of ["watcher callback", "component event handler", "mounted hook"])
      expect(crashOf(info), info).toBeNull();
  });
});

describe("the details of an error", () => {
  it("are its name and its message, with no secret of an address", () => {
    const told = crashDetails(
      new Error(
        "GET https://b.example/invite/s3cret?token=abc#part and /api/invitations/k9x/join, " +
          "/call/r00m/zed, /_nuxt/a.js?v=1 failed",
      ),
    );
    expect(told).toMatch(/^Error: GET https:\/\/b\.example\/invite\/…/);
    for (const secret of ["s3cret", "token", "abc", "part", "k9x", "r00m", "zed", "v=1"])
      expect(told).not.toContain(secret);
    expect(told).toContain("/_nuxt/a.js");
  });

  it("keep what was read and leave out what was written", () => {
    expect(crashDetails(new TypeError("Cannot read properties of null (reading 'body')"))).toBe(
      "TypeError: Cannot read properties of null (reading 'body')",
    );
    for (const error of [
      new SyntaxError(`Unexpected token 'h', "habari" is not valid JSON`),
      new TypeError("Cannot use 'in' operator to search for 'x' in habari yako"),
      new TypeError("Cannot create property 'x' on string 'habari'"),
      new DOMException("The tag name provided ('habari yako') is not a valid name."),
    ])
      expect(crashDetails(error)).not.toContain("habari");
  });

  it("are cut short, and survive whatever was thrown", () => {
    expect(crashDetails(new Error("a".repeat(900))).length).toBeLessThan(320);
    expect(crashDetails(null)).toBe("Error");
    expect(crashDetails("habari yako")).toBe("Error");
  });
});
