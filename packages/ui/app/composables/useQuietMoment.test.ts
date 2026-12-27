// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, type EffectScope, type Ref } from "vue";

import { useQuietMoment } from "./useQuietMoment";

/*
 * When something may open by itself: nobody typing, nothing else open.
 */

let scope: EffectScope;
let quiet: Ref<boolean>;

function begin() {
  scope = effectScope();
  quiet = scope.run(useQuietMoment)!;
}

/** Changes to the page are told of a moment after they are made. */
const settled = () => vi.advanceTimersByTimeAsync(0);
const add = (markup: string) => {
  document.body.insertAdjacentHTML("beforeend", markup);
  return document.body.lastElementChild as HTMLElement;
};
const box = () => document.querySelector("textarea")!;
function type(words: string) {
  box().focus();
  box().dispatchEvent(new KeyboardEvent("keydown", { key: "a", bubbles: true }));
  box().value = words;
  box().dispatchEvent(new InputEvent("input", { bubbles: true }));
}

beforeEach(() => {
  vi.useFakeTimers();
  document.body.innerHTML = "<main><textarea></textarea><button>Elsewhere</button></main>";
});
afterEach(() => {
  scope.stop();
  vi.useRealTimers();
});

describe("a quiet moment", () => {
  it("is now, when nothing is going on", () => {
    begin();
    expect(quiet.value).toBe(true);
  });

  it.each([
    ["a dialog", '<div role="dialog"></div>'],
    ["a call ringing", '<div role="alertdialog"></div>'],
    ["a call", "<div data-call-window></div>"],
    ["a call being joined", "<span data-call-joining></span>"],
    ["a menu", '<div role="menu"></div>'],
    ["an open list of choices", '<div role="listbox"></div>'],
    ["a tour", '<div class="driver-popover"></div>'],
  ])("waits for %s to go", async (_, markup) => {
    const open = add(`<div>${markup}</div>`);
    begin();
    expect(quiet.value).toBe(false);

    open.remove();
    await settled();
    expect(quiet.value).toBe(true);

    add(markup);
    await settled();
    expect(quiet.value).toBe(false);
  });

  it("does not wait for a list that is there but put away", () => {
    add('<ul role="listbox" style="display: none"></ul>');
    begin();
    expect(quiet.value).toBe(true);
  });

  it("sees a list that closes as the keyboard leaves its box", async () => {
    // As v-show does: put away when Vue next draws, and still on the page.
    const list = add('<ul role="listbox"></ul>');
    box().addEventListener("blur", () => nextTick(() => (list.style.display = "none")));
    box().focus();
    begin();
    await vi.advanceTimersByTimeAsync(6_000);
    expect(quiet.value).toBe(false);

    box().blur();
    await settled();
    expect(quiet.value).toBe(true);
  });

  it("waits five seconds after the last key", async () => {
    begin();
    type("a");
    type("");
    expect(quiet.value).toBe(false);

    await vi.advanceTimersByTimeAsync(4_000);
    type("");
    await vi.advanceTimersByTimeAsync(4_900);
    expect(quiet.value).toBe(false);
    await vi.advanceTimersByTimeAsync(200);
    expect(quiet.value).toBe(true);
  });

  it("waits for as long as the box being written in holds words", async () => {
    begin();
    type("Habari");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(quiet.value).toBe(false);

    document.querySelector("button")!.focus();
    await settled();
    expect(quiet.value).toBe(true);
    box().focus();
    await settled();
    expect(quiet.value).toBe(false);
  });

  it("counts words that were there before it was asked", () => {
    box().value = "Habari";
    box().focus();
    begin();
    expect(quiet.value).toBe(false);
  });

  it("gives somebody in an empty box the same five seconds", async () => {
    // They may have sent a message a moment ago, and be about to go on.
    box().focus();
    begin();
    expect(quiet.value).toBe(false);
    await vi.advanceTimersByTimeAsync(5_100);
    expect(quiet.value).toBe(true);
  });

  it("does not take a ticked box for one with words", () => {
    add('<input type="checkbox" checked>').focus();
    begin();
    expect(quiet.value).toBe(true);
  });

  it("leaves nothing listening when it is over", async () => {
    const added = vi.spyOn(document, "addEventListener");
    const removed = vi.spyOn(document, "removeEventListener");
    const disconnected = vi.spyOn(MutationObserver.prototype, "disconnect");
    begin();
    type("a");
    // jsdom keeps a timer of its own for a box that was written in.
    const timers = vi.getTimerCount();
    scope.stop();

    expect(added.mock.calls.length).toBeGreaterThan(0);
    expect(removed.mock.calls.map(([name]) => name).sort()).toEqual(
      added.mock.calls.map(([name]) => name).sort(),
    );
    expect(disconnected).toHaveBeenCalledOnce();
    expect(vi.getTimerCount()).toBe(timers - 1);
  });
});
