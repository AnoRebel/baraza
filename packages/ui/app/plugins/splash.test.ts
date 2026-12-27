import { readFileSync } from "node:fs";

import { expect, it } from "vitest";

/** What the rules of a file set, by selector; of two for the same one, the last. */
function set(file: string, name: string) {
  const css = readFileSync(new URL(file, import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const found = new Map<string, string>();
  for (const [, selectors, body] of css.matchAll(/([^{};]+)\{([^{}]*)\}/g)) {
    const value = body!.match(new RegExp(`${name}:\\s*(.+?)\\s*(?:;|$)`))?.[1];
    if (value)
      for (const selector of selectors!.replaceAll('"', "").split(","))
        found.set(selector.trim(), value);
  }
  return found;
}

const SPLASH = "../spa-loading-template.html";
const MATERIALS = "../assets/css/materials.generated.css";
const CONTRAST = ":root[data-contrast=more]:is(.dark";

it("opens on the same ground a material or high contrast then brings", () => {
  const splash = set(SPLASH, "--background");
  const materials = set(MATERIALS, "--background");

  const brought = [...materials.keys()].filter((it) => /^(\.dark)?\[data-theme=\w+\]$/.test(it));
  expect(brought).toHaveLength(12);
  for (const selector of brought)
    expect(splash.get(selector), selector).toBe(materials.get(selector));
  expect(splash.get(".dark[data-contrast=more]")).toBe(materials.get(CONTRAST));
});

it("draws the mark on each palette's light accent, deep enough for white", () => {
  const splash = set(SPLASH, "--mark");
  const accents = new Map([
    ...set("../assets/css/main.css", "--primary"),
    ...set(MATERIALS, "--primary"),
  ]);

  const light = [...accents.keys()].filter((it) => /^(:root|\[data-theme=\w+\])$/.test(it));
  expect(light).toHaveLength(8);
  for (const selector of light) expect(splash.get(selector), selector).toBe(accents.get(selector));
  expect(splash.get(".dark[data-contrast=more]")).toBe(accents.get(CONTRAST));
});
