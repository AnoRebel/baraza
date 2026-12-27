import { readFileSync } from "node:fs";

import { expect, it } from "vitest";

/** The rules of a stylesheet that set a ground, by their first selector. */
function grounds(file: string) {
  const css = readFileSync(new URL(file, import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const found = new Map<string, string[]>();
  for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*--background:[^{}]*)\}/g)) {
    const value = (name: string) => body!.match(new RegExp(`${name}:\\s*(.+?)\\s*(?:;|$)`))![1]!;
    for (const selector of selectors!.replaceAll('"', "").split(","))
      found.set(selector.trim(), [value("--background"), value("--primary")]);
  }
  return found;
}

it("opens on the same colours a material or high contrast then brings", () => {
  const splash = grounds("../spa-loading-template.html");
  const materials = grounds("../assets/css/materials.generated.css");

  const brought = [...materials.keys()].filter((it) => /^(\.dark)?\[data-theme=\w+\]$/.test(it));
  expect(brought).toHaveLength(12);
  for (const selector of brought)
    expect(splash.get(selector), selector).toEqual(materials.get(selector));
  expect(splash.get(".dark[data-contrast=more]")).toEqual(
    materials.get(":root[data-contrast=more]:is(.dark"),
  );
});
