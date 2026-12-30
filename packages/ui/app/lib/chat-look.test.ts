import { describe, expect, it } from "vitest";

import en from "../../locales/en.json";
import sw from "../../locales/sw.json";
import { bubbleShades, CHAT_COLOURS, CHAT_PATTERNS, drawLook, UNCHOSEN } from "./chat-look";
import { parseColour } from "./theme";

type Rgb = NonNullable<ReturnType<typeof parseColour>>;

/** Measured here again, from the formula, rather than by the code under test. */
function ratio(one: Rgb, other: Rgb): number {
  const luminance = ({ r, g, b }: Rgb) => {
    const [lr, lg, lb] = [r, g, b].map((channel) =>
      channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4,
    );
    return 0.2126 * lr! + 0.7152 * lg! + 0.0722 * lb!;
  };
  const [dark, light] = [luminance(one), luminance(other)].sort((a, b) => a - b);
  return (light! + 0.05) / (dark! + 0.05);
}

/** Text drawn at part of its strength, as a browser lays it over a ground. */
function faded(text: Rgb, ground: Rgb, strength: number): Rgb {
  const mix = (over: number, under: number) => over * strength + under * (1 - strength);
  return { r: mix(text.r, ground.r), g: mix(text.g, ground.g), b: mix(text.b, ground.b) };
}

/** 1,000 colours evenly through the whole range, and every grey. */
const steps = Array.from({ length: 10 }, (_, at) => Math.round((at * 255) / 9));
const hex = (...channels: number[]) =>
  `#${channels.map((channel) => channel.toString(16).padStart(2, "0")).join("")}`;
const colours = [
  ...steps.flatMap((r) => steps.flatMap((g) => steps.map((b) => hex(r, g, b)))),
  ...Array.from({ length: 256 }, (_, grey) => hex(grey, grey, grey)),
];

describe("the shades of a bubble", () => {
  it("can be read on every colour, the words at 85% strength included", () => {
    const unreadable = colours.flatMap((colour) => {
      const shades = bubbleShades(colour);
      if (!shades) return [`${colour} was refused`];
      return (["light", "dark"] as const).flatMap((mode) => {
        const ground = parseColour(shades[mode].ground)!;
        const text = parseColour(shades[mode].text)!;
        const measured = ratio(faded(text, ground, 0.85), ground);
        return measured >= 4.5 ? [] : [`${colour} in ${mode}: ${measured.toFixed(2)}`];
      });
    });
    expect(unreadable).toEqual([]);
  });

  it("is the colour as it was chosen in light, and does not glare in dark", () => {
    const pale = bubbleShades("#ffe4b5")!;
    expect(pale.light.ground).toBe("#ffe4b5");
    const dark = parseColour(pale.dark.ground)!;
    // The hue stays: still more red than green, and more green than blue.
    expect(dark.r).toBeGreaterThan(dark.g);
    expect(dark.g).toBeGreaterThan(dark.b);
    expect(ratio(dark, { r: 0, g: 0, b: 0 })).toBeLessThan(5);
    // Dark enough already, and so the same in both.
    expect(bubbleShades("#14213d")!.dark.ground).toBe("#14213d");
  });

  it("reads oklch, and builds what it gives from the numbers alone", () => {
    const shades = bubbleShades("oklch(0.7 0.1 200)")!;
    for (const { ground, text } of [shades.light, shades.dark]) {
      expect(ground).toMatch(/^#[0-9a-f]{6}$/);
      expect(text).toMatch(/^#[0-9a-f]{6}$/);
    }
  });

  it("gives nothing for what is not a colour", () => {
    for (const wrong of [
      "",
      "mauve",
      "url(x)",
      "oklch(0.7 0.1 200); x",
      "oklch(. . .)",
      `oklch(${"9".repeat(400)} 0 0)`,
    ])
      expect(bubbleShades(wrong), wrong.slice(0, 20)).toBeNull();
  });
});

describe("drawing a look", () => {
  it("sets nothing at all where nothing was chosen", () => {
    expect(drawLook(UNCHOSEN)).toEqual({});
    // Kept for going back to, and not in use.
    expect(drawLook({ ...UNCHOSEN, colour: "#ff0000", pattern: "dots" })).toEqual({});
  });

  it("draws a choice that has nothing to show as plain", () => {
    expect(drawLook({ ...UNCHOSEN, background: "colour" })).toEqual({});
    expect(drawLook({ ...UNCHOSEN, background: "colour", colour: "mauve" })).toEqual({});
    expect(drawLook({ ...UNCHOSEN, background: "pattern" })).toEqual({});
    expect(drawLook({ ...UNCHOSEN, background: "picture", picture: "/p" })).toEqual({});
  });

  it("colours one side without touching the other", () => {
    const drawn = drawLook({ ...UNCHOSEN, mine: "#14213d" });
    expect(drawn["data-chat-mine"]).toBe("");
    expect(drawn).not.toHaveProperty("data-chat-others");
    expect(drawn).not.toHaveProperty("data-chat-ground");
    expect(Object.keys(drawn.style!).every((name) => name.startsWith("--chat-mine"))).toBe(true);
  });

  it("puts each background on, a pattern by its name", () => {
    expect(drawLook({ ...UNCHOSEN, background: "colour", colour: "#14213d" })).toEqual({
      "data-chat-ground": "colour",
      style: { "--chat-ground-light": "#14213d", "--chat-ground-dark": "#14213d" },
    });
    for (const pattern of CHAT_PATTERNS)
      expect(drawLook({ ...UNCHOSEN, background: "pattern", pattern })["data-chat-ground"]).toBe(
        pattern,
      );
  });

  it("lets as much of a picture show as was asked for", () => {
    const look = { ...UNCHOSEN, background: "picture", strength: 70 } as const;
    expect(drawLook(look, '/a"b')).toEqual({
      "data-chat-ground": "picture",
      style: { "--chat-picture": 'url("/a\\"b")', "--chat-cover": "30%" },
    });
  });
});

describe("the ready-made colours", () => {
  it("have a name in both languages, and are drawn in light just as they are shown", () => {
    expect(CHAT_COLOURS).toHaveLength(8);
    for (const { name, bubble, soft } of CHAT_COLOURS) {
      for (const words of [en, sw]) expect(words.projects.colour).toHaveProperty(name);
      for (const colour of [bubble, soft]) expect(bubbleShades(colour)!.light.ground).toBe(colour);
    }
  });
});
