import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

import { AA_CONTRAST, MATERIALS, contrastRatio, parseColour } from "#layers/ui/app/lib/theme";

/**
 * The red that says something is wrong or cannot be undone is readable wherever
 * it is written: on each ground, on a tint of itself on that ground, and under
 * the words of a filled button.
 *
 * One red does all three, in every palette, so a palette that darkens or
 * lightens it for one of them is measured against the others here.
 */

const here = dirname(fileURLToPath(import.meta.url));
const read = (name: string) =>
  readFileSync(join(here, name), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

/** The colours the rule with this selector sets. */
function rule(css: string, selector: string): Record<string, string> {
  const start = css.indexOf(`${selector} {`);
  expect(start, selector).toBeGreaterThan(-1);
  const body = css.slice(css.indexOf("{", start) + 1, css.indexOf("}", start));
  return Object.fromEntries(
    [...body.matchAll(/--([a-z0-9-]+):\s*([^;]+);/g)].map(([, name, value]) => [name!, value!]),
  );
}

const main = read("main.css");
const generated = read("materials.generated.css");

/** How much of the red is left in a button that is pointed at. */
const pointedAt =
  Number(
    main.match(
      /--color-destructive-hover: color-mix\(in srgb, var\(--destructive\) (\d+)%, var\(--foreground\)\)/,
    )?.[1],
  ) / 100;

const PALETTES: [string, Record<string, string>][] = [
  ["the default, light", rule(main, "\n:root")],
  ["the default, dark", rule(main, "\n:root:not(.light)")],
  ["Warm, light", rule(main, '\n[data-theme="congrator"]')],
  ["Warm, dark", rule(main, '\n[data-theme="congrator"]:not(.light)')],
  ...MATERIALS.flatMap((material): [string, Record<string, string>][] => {
    const light = rule(generated, `\n[data-theme="${material}"]`);
    const dark = rule(generated, `\n:root:not(.light) [data-theme="${material}"]`);
    return [
      [`${material}, light`, light],
      [`${material}, dark`, { ...light, ...dark }],
    ];
  }),
];

/** What a colour let through at this strength looks like over another, as hex. */
function over(colour: string, strength: number, ground: string): string {
  const [top, under] = [parseColour(colour)!, parseColour(ground)!];
  const mixed = [top.r, top.g, top.b].map(
    (channel, i) => channel * strength + [under.r, under.g, under.b][i]! * (1 - strength),
  );
  return `#${mixed
    .map((c) =>
      Math.round(c * 255)
        .toString(16)
        .padStart(2, "0"),
    )
    .join("")}`;
}

/*
 * The grounds red words are written on, and the strongest tint of the red that
 * comes between them there: bg-destructive/15 on a page, a panel or a dialog,
 * and /10, a pressed or refused thing, in anything set into one.
 */
const GROUNDS: [string, number][] = [
  ["background", 0.15],
  ["surface", 0.15],
  ["surface-raised", 0.15],
  ["muted", 0.1],
  ["surface-sunken", 0.1],
];

describe.each(PALETTES)("the red of %s", (_, colours) => {
  const red = colours.destructive!;

  it.each(GROUNDS)("is readable on %s, bare and tinted", (name, tint) => {
    const ground = colours[name]!;
    if (ground.startsWith("color-mix(") && ground.includes("black")) {
      // The background made darker still, so the background is the harder one.
      return;
    }
    for (const strength of [0, tint]) {
      const ratio = contrastRatio(red, over(red, strength, ground));
      expect(ratio, `${red} on ${strength * 100}% of itself over ${ground}`).toBeGreaterThanOrEqual(
        AA_CONTRAST,
      );
    }
  });

  it("carries the words of a filled button, at rest and pointed at", () => {
    const words = colours["destructive-foreground"]!;
    // Button's destructive variant: bg-destructive, and pointed at
    // bg-destructive-hover, the red with a little of the foreground in it.
    for (const fill of [red, over(red, pointedAt, colours.foreground!)]) {
      expect(contrastRatio(words, fill), `${words} on ${fill}`).toBeGreaterThanOrEqual(AA_CONTRAST);
    }
  });
});
