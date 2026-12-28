import type { ChatLook } from "@baraza/types";

import {
  AA_CONTRAST,
  FOREGROUNDS,
  oklchToRgb,
  parseColour,
  ratioBetween,
  rgbToOklch,
  type Rgb,
} from "#layers/ui/app/lib/theme";

/*
 * How somebody has their own chats look, as something to put on an element.
 *
 * What is drawn is in chat-look.css, which reads the values set here and leaves
 * all of it out in high contrast. It goes on whatever scrolls the messages, a
 * conversation, a thread or the sample beside the choices, so that the three
 * cannot come to look different.
 */

/** Somebody who has chosen nothing, as the server says it. */
export const UNCHOSEN: ChatLook = {
  mine: "",
  others: "",
  background: "",
  colour: "",
  pattern: "",
  strength: 40,
  picture: "",
};

/** The patterns there are, by the names the server knows. */
export const CHAT_PATTERNS = ["dots", "lines", "waves", "weave"] as const;

/**
 * The ready-made colours, by the names they are read out by: one for a bubble,
 * and a paler one for behind them all.
 */
export const CHAT_COLOURS = [
  { name: "blue", bubble: "#1d4ed8", soft: "#dbeafe" },
  { name: "teal", bubble: "#115e59", soft: "#ccfbf1" },
  { name: "green", bubble: "#166534", soft: "#dcfce7" },
  { name: "yellow", bubble: "#fde047", soft: "#fef9c3" },
  { name: "orange", bubble: "#fdba74", soft: "#ffedd5" },
  { name: "pink", bubble: "#f9a8d4", soft: "#fce7f3" },
  { name: "violet", bubble: "#6d28d9", soft: "#ede9fe" },
  { name: "grey", bubble: "#475569", soft: "#e2e8f0" },
] as const;

/** A bubble's colour, and that of the words on it. */
export interface Shade {
  ground: string;
  text: string;
}

/** How strongly the quietest words in a bubble are written: "edited", the time left. */
const QUIET = 0.85;

/** The lightest a bubble is in dark, as an oklch lightness: a pale one would glare. */
const DARK_LIGHTEST = 0.45;

const TEXTS = [parseColour(FOREGROUNDS.light)!, parseColour(FOREGROUNDS.dark)!];

function hex({ r, g, b }: Rgb): string {
  const pair = (channel: number) =>
    Math.round(channel * 255)
      .toString(16)
      .padStart(2, "0");
  return `#${pair(r)}${pair(g)}${pair(b)}`;
}

/** How well a bubble's quietest words read on it. */
function quietRatio(text: Rgb, ground: Rgb): number {
  const mix = (over: number, under: number) => over * QUIET + under * (1 - QUIET);
  return ratioBetween(
    { r: mix(text.r, ground.r), g: mix(text.g, ground.g), b: mix(text.b, ground.b) },
    ground,
  );
}

/**
 * The nearest shade of a colour that can be read on, and what to write on it in.
 *
 * Near-black or near-white is picked first, whichever reads better, and then
 * the shade moves away from it: a colour in the middle reads with neither as
 * it is.
 */
function readable(chosen: Rgb, lightest: number): Shade {
  const { lightness, chroma, hue } = rgbToOklch(chosen);
  const start = Math.min(lightness, lightest);
  let ground = start === lightness ? chosen : oklchToRgb(start, chroma, hue);
  const text = TEXTS.reduce((one, other) =>
    quietRatio(one, ground) >= quietRatio(other, ground) ? one : other,
  );
  const step = text === TEXTS[0] ? -0.01 : 0.01;

  // As it will be shown, since rounding to what a screen has can lose a little.
  const shown = () => parseColour(hex(ground))!;
  for (let at = start + step; quietRatio(text, shown()) < AA_CONTRAST; at += step)
    ground = oklchToRgb(at, chroma, hue);
  return { ground: hex(ground), text: hex(text) };
}

/**
 * What a colour somebody chose becomes in light and in dark, or null where it
 * is not a colour. No colour is refused: there is a readable shade of each.
 *
 * Written from the numbers that were read, never from the text they came in.
 */
export function bubbleShades(colour: string): { light: Shade; dark: Shade } | null {
  const chosen = parseColour(colour);
  // What is shaped like a colour may still hold numbers that are not any.
  if (!chosen || ![chosen.r, chosen.g, chosen.b].every(Number.isFinite)) return null;
  return { light: readable(chosen, Infinity), dark: readable(chosen, DARK_LIGHTEST) };
}

/** What a look puts on an element, to be given to v-bind. */
export interface DrawnLook {
  "data-chat-mine"?: "";
  "data-chat-others"?: "";
  /** "colour", "picture", or the pattern's own name. */
  "data-chat-ground"?: string;
  style?: Record<string, string>;
}

/**
 * Draws a look on an element: attributes for the stylesheet, and the values it
 * reads. Nothing chosen gives nothing, so that chats look as they always did.
 *
 * The picture's address is given only once it has loaded. Without one, as with
 * a colour or a pattern that was never picked, the background stays plain.
 */
export function drawLook(look: ChatLook, picture = ""): DrawnLook {
  const drawn: DrawnLook = {};
  const style: Record<string, string> = {};

  for (const side of ["mine", "others"] as const) {
    const shades = bubbleShades(look[side]);
    if (!shades) continue;
    drawn[`data-chat-${side}`] = "";
    for (const mode of ["light", "dark"] as const) {
      style[`--chat-${side}-${mode}`] = shades[mode].ground;
      style[`--chat-${side}-text-${mode}`] = shades[mode].text;
    }
  }

  const ground = look.background === "colour" ? bubbleShades(look.colour) : null;
  if (ground) {
    drawn["data-chat-ground"] = "colour";
    style["--chat-ground-light"] = ground.light.ground;
    style["--chat-ground-dark"] = ground.dark.ground;
  } else if (look.background === "pattern" && look.pattern) {
    drawn["data-chat-ground"] = look.pattern;
  } else if (look.background === "picture" && picture) {
    drawn["data-chat-ground"] = "picture";
    style["--chat-picture"] = `url(${JSON.stringify(picture)})`;
    // How much of the palette's own background lies over it.
    style["--chat-cover"] = `${100 - look.strength}%`;
  }

  if (Object.keys(style).length) drawn.style = style;
  return drawn;
}
