import { describe, expect, it } from "vitest";

import { linesOf, linkHere } from "./share";

describe("the address a code holds", () => {
  it.each([
    ["chat.example.org", "https://chat.example.org/u/neema"],
    ["https://chat.example.org/", "https://chat.example.org/u/neema"],
    ["http://10.0.0.4:8080", "http://10.0.0.4:8080/u/neema"],
    // As the server reads its own address where somebody is trying it out.
    ["localhost:8080", "http://localhost:8080/u/neema"],
    ["127.0.0.1:8080", "http://127.0.0.1:8080/u/neema"],
  ])("is the server's own: %s", (canonical, link) => {
    expect(linkHere(canonical, "/u/neema")).toBe(link);
  });

  it.each([[""], [" "], [undefined]])("is none where the server has none: %j", (canonical) => {
    expect(linkHere(canonical, "/u/neema")).toBe("");
  });
});

describe("a name under a code", () => {
  const upTo = (length: number) => (text: string) => [...text].length <= length;

  it("keeps to one line where it fits", () => {
    expect(linesOf("Neema Mushi", upTo(20))).toEqual(["Neema Mushi"]);
  });

  it("breaks between words, and within one that is too long", () => {
    expect(linesOf("Neema Mushi wa Moshi", upTo(12))).toEqual(["Neema Mushi", "wa Moshi"]);
    expect(linesOf("a".repeat(25), upTo(10)).join("")).toBe("a".repeat(25));
    expect(linesOf("a".repeat(25), upTo(10))).toHaveLength(3);
  });

  it("breaks a name written without spaces, and never inside a character", () => {
    const lines = linesOf("東京都の開発者の集まり", upTo(6));
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.join("")).toBe("東京都の開発者の集まり");

    const family = "👩‍👩‍👧";
    const units = (text: string) => text.length <= family.length * 2;
    for (const line of linesOf(family.repeat(5), units))
      expect(line.replaceAll(family, "")).toBe("");
  });
});
