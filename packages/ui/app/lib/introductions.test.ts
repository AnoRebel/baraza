// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";

import en from "../../locales/en.json";
import sw from "../../locales/sw.json";
import { busy, chatTour, filesTour } from "./introductions";

describe("not interrupting", () => {
  beforeEach(() => (document.body.innerHTML = "<main><textarea></textarea></main>"));
  const add = (markup: string) => document.body.insertAdjacentHTML("beforeend", markup);

  it("finds nothing in the way of an empty message box", () => {
    expect(busy()).toBe(false);
  });

  it("waits for somebody writing a message", () => {
    document.querySelector("textarea")!.value = "Habari";
    expect(busy()).toBe(true);
  });

  it.each([
    ["a dialog", '<div role="dialog"></div>'],
    ["a menu", '<div role="menu"></div>'],
    ["a call ringing", '<div role="alertdialog"></div>'],
    ["a call", "<div data-call-window></div>"],
    ["a panel", "<aside data-panel></aside>"],
    ["a file being sent", "<div data-uploads></div>"],
  ])("waits for %s", (_, markup) => {
    add(markup);
    expect(busy()).toBe(true);
  });
});

describe("what the introductions say", () => {
  const lookUp = (words: object) => (key: string) =>
    key
      .split(".")
      .reduce<unknown>((at, part) => (at as Record<string, unknown>)?.[part], words) as string;

  it.each([
    ["English", en],
    ["Swahili", sw],
  ])("has every word in %s", (_, words) => {
    for (const { popover } of [...chatTour(lookUp(words)), ...filesTour(lookUp(words))]) {
      expect(popover?.title).toBeTypeOf("string");
      expect(popover?.description).toBeTypeOf("string");
    }
  });

  it("keeps the one to files to three steps", () => {
    expect(filesTour((key) => key)).toHaveLength(3);
  });
});
