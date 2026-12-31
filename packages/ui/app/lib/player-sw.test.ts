import { describe, expect, it } from "vitest";
import en from "@videojs/html/i18n/locales/en";

import { sw } from "./player-sw";

/** Every label by its full name, with the blanks its text has to fill. */
function blanks(pack: object, before = ""): Record<string, string[]> {
  return Object.fromEntries(
    Object.entries(pack).flatMap(([key, value]) =>
      typeof value === "string"
        ? [[before + key, (value.match(/\{\w+\}/g) ?? []).sort()]]
        : Object.entries(blanks(value, `${before}${key}.`)),
    ),
  );
}

/*
 * The player's own types let a label be missing or say less than it should, so
 * a new version that adds one would read it out in English and nothing would
 * say so.
 */
describe("the player's labels in Swahili", () => {
  it("are the ones the player asks for, with the same blanks", () => {
    expect(blanks(sw)).toEqual(blanks(en));
  });
});
