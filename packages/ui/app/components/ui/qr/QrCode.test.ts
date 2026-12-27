import { readFileSync } from "node:fs";
import { join } from "node:path";

import { encode } from "uqr";
import { describe, expect, it, vi } from "vitest";
import { computed, createSSRApp } from "vue";
import { renderToString } from "vue/server-renderer";

import { compileComponent } from "../../../lib/testing/compile";

/*
 * A code that can be scanned, and what it must never do with its text.
 *
 * Drawn for real and read back square by square, since a drawing that is one
 * square out looks right and scans as nothing.
 */

const HERE = import.meta.dirname;
const manager = readFileSync(join(HERE, "..", "..", "SecondFactorManager.vue"), "utf8");

vi.stubGlobal("computed", computed);
const QrCode = compileComponent(join(HERE, "QrCode.vue"), { uqr: { encode } });
const draw = (value: string) =>
  renderToString(createSSRApp(QrCode, { value, label: "Code to scan" }));

/** Which squares a drawing darkens, from the runs in its path. */
function squares(svg: string): boolean[][] {
  const size = Number(/viewBox="0 0 (\d+) \1"/.exec(svg)![1]);
  const dark = Array.from({ length: size }, () => Array<boolean>(size).fill(false));
  const path = / d="([^"]*)"/.exec(svg)![1]!;
  const runs = [...path.matchAll(/M(\d+) (\d+)h(\d+)v1h-\3z/g)];
  // Nothing in the path but runs.
  expect(runs.map(([run]) => run).join("")).toBe(path);
  for (const [, x, y, length] of runs)
    for (let i = 0; i < Number(length); i++) dark[Number(y)]![Number(x) + i] = true;
  return dark;
}

describe("the code", () => {
  const value = "otpauth://totp/Baraza:amina?secret=JBSWY3DPEHPK3PXP&issuer=Baraza";

  it("draws the squares the encoder gives, with a clear edge of four", async () => {
    const drawn = squares(await draw(value));
    expect(drawn).toEqual(encode(value, { ecc: "M", border: 4 }).data);

    const last = drawn.length - 1;
    for (let i = 0; i < 4; i++) {
      expect([...drawn[i]!, ...drawn[last - i]!]).not.toContain(true);
      expect(drawn.some((row) => row[i] || row[last - i])).toBe(false);
    }
  });

  it("is black on white whatever the theme", async () => {
    const svg = await draw(value);
    expect(svg.match(/fill="[^"]*"/g)).toEqual(['fill="#fff"', 'fill="#000"']);
    expect(svg).not.toMatch(/currentColor|bg-background|text-foreground|dark:/);
  });

  it("is a picture whose spoken name is the label, and holds the value nowhere else", async () => {
    const svg = await draw(value);
    expect(svg).toContain('role="img"');
    expect(svg).toContain('aria-label="Code to scan"');
    expect(svg).not.toMatch(/otpauth|JBSWY3DPEHPK3PXP/);
  });

  it("draws nothing for a value too long to encode", async () => {
    expect(await draw("x".repeat(5000))).not.toContain("<svg");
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
