import { readFileSync } from "node:fs";
import { join } from "node:path";

import { encode } from "uqr";
import { describe, expect, it } from "vitest";

/*
 * A code that can be scanned, and what it must never do with its text.
 *
 * Read rather than mounted, like the neighbouring components' tests. The
 * encoder itself is exercised for real, since "too long" is its decision.
 */

const HERE = import.meta.dirname;
const source = readFileSync(join(HERE, "QrCode.vue"), "utf8");
const manager = readFileSync(join(HERE, "..", "..", "SecondFactorManager.vue"), "utf8");

describe("the code", () => {
  it("is black on white whatever the theme", () => {
    expect(source).toContain('fill="#fff"');
    expect(source).toContain('fill="#000"');
    // Nothing that follows the theme's colours.
    expect(source).not.toMatch(/currentColor|bg-background|text-foreground|dark:/);
  });

  it("leaves a clear edge of four squares", () => {
    expect(source).toContain("const BORDER = 4");
    expect(source).toContain('ecc: "M"');
    const { size } = encode("https://example.test/a", { ecc: "M", border: 4 });
    const { data } = encode("https://example.test/a", { ecc: "M", border: 4 });
    for (let i = 0; i < 4; i++) {
      expect(data[i]!.slice(0, size).some(Boolean)).toBe(false);
      expect(data[size - 1 - i]!.some(Boolean)).toBe(false);
      expect(data.every((row) => !row[i] && !row[size - 1 - i])).toBe(true);
    }
  });

  it("is a picture whose spoken name is the label, and holds the value nowhere else", () => {
    expect(source).toContain('role="img"');
    expect(source).toContain(':aria-label="label"');
    expect(source).not.toContain("v-html");
    expect(source).not.toMatch(/:[\w-]+="(props\.)?value"/);
    expect(source).not.toMatch(/console\./);
  });

  it("draws nothing for a value too long to encode", () => {
    expect(() => encode("x".repeat(5000), { ecc: "M", border: 4 })).toThrow(RangeError);
    expect(source).toContain("catch");
    expect(source).toContain('v-if="drawing"');
  });
});

describe("two-step setup", () => {
  it("draws the address to scan and keeps the key to type below it", () => {
    expect(manager).toMatch(/<QrCode[^>]*:value="setup\.url"/);
    expect(manager.indexOf("<QrCode")).toBeLessThan(manager.indexOf("{{ setup.secret }}"));
    // The spoken name is a fixed phrase, not the address.
    expect(manager).toMatch(/<QrCode[^>]*:label="\$ts\('auth\.codeToScan'\)"/s);
  });
});
