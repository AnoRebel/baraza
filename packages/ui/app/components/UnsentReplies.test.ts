// @vitest-environment jsdom
import { join } from "node:path";

import * as vue from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useDrafts } from "#layers/ui/app/composables/useDraft";
import type { UnsentReply } from "#layers/ui/app/composables/useUnsentReplies";
import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";

/*
 * Where the words of a reply that was not sent go, and when the application may
 * stop keeping them.
 */

for (const name of ["ref", "watch"] as const) vi.stubGlobal(name, vue[name]);
const user = vue.ref<{ address: string } | null>(null);
let held: Array<UnsentReply & { who: string; key: string }> = [];
const changed = vue.ref(0);
const opened = vi.fn();
/** One at a time, as between the windows of a browser. */
let turn: Promise<unknown> = Promise.resolve();
const alone = (work: () => Promise<void>) => (turn = turn.then(work));
const letGo = vi.fn(async (tokens: string[]) => {
  held = held.filter(({ token }) => !tokens.includes(token));
});
vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key }));
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useDrafts", useDrafts);
vi.stubGlobal("useUnsentReplies", () => ({
  of: async (who: string, room: string, thread?: string) =>
    held.filter(
      (one) => one.who === who && one.key === (thread ? `${room}/thread/${thread}` : room),
    ),
  letGo,
  alone,
  opened,
  changed,
}));

const copy = vi.fn();
const compile = () =>
  compileComponent(join(import.meta.dirname, "UnsentReplies.vue"), {
    "@vueuse/core": { useClipboard: () => ({ copy, copied: vue.ref(false), text: vue.ref("") }) },
    "#layers/ui/app/components/ui/button": {
      Button: vue.defineComponent(
        (_, { slots }) =>
          () =>
            vue.h("button", slots.default?.()),
      ),
    },
  });
const UnsentReplies = compile();

const amina = "@amina@hapa.example";
let count = 0;
const reply = (text: string, more = {}) => ({
  token: `t${count++}`,
  who: amina,
  key: "room",
  text,
  state: "failed",
  ...more,
});
async function show(props = {}, component = UnsentReplies) {
  const { root, given, close } = showComponent(component, {
    roomId: "room",
    draftKey: "room",
    usable: true,
    ...props,
  });
  shown.push(close);
  await settled();
  return { given, text: () => root.textContent!, buttons: () => root.querySelectorAll("button") };
}

let shown: Array<() => void> = [];
afterEach(() => {
  for (const close of shown) close();
  shown = [];
});

beforeEach(() => {
  localStorage.clear();
  letGo.mockClear();
  user.value = { address: amina };
});

describe("a reply that was not sent", () => {
  it("goes in the message box, oldest first, and is kept there from then on", async () => {
    held = [reply("one"), reply("two")];
    useDrafts().keep("room", "about the hall");
    letGo.mockImplementationOnce(async () => {
      expect(localStorage.getItem(`baraza.drafts/${amina}`)).toContain("one\\ntwo");
      held = [];
    });
    const wrapper = await show();
    expect(useDrafts().of("room")).toBe("about the hall\none\ntwo");
    expect(held).toEqual([]);
    expect(wrapper.text()).toBe("");
  });

  it("waits for whoever wrote it", async () => {
    held = [reply("mine")];
    user.value = { address: "@juma@hapa.example" };
    const wrapper = await show();
    Object.assign(wrapper.given, { usable: false });
    await settled();
    expect([useDrafts().of("room"), wrapper.text()]).toEqual(["", ""]);

    user.value = { address: amina };
    Object.assign(wrapper.given, { usable: true });
    await settled();
    expect(useDrafts().of("room")).toBe("mine");
  });

  it("belongs to its thread, and is heard of while that is open", async () => {
    held = [reply("in the thread", { key: "room/thread/$root" })];
    await show();
    expect(useDrafts().of("room")).toBe("");
    await show({ threadRoot: "$root", draftKey: "room/thread/$root" });
    held.push(reply("and another", { key: "room/thread/$root" }));
    changed.value++;
    await settled();
    expect(useDrafts().of("room/thread/$root")).toBe("in the thread\nand another");
  });

  it("goes in one message box, where two windows show the conversation", async () => {
    held = [reply("on my way")];
    // Each window has a page of its own, which knows nothing of the other's.
    const Another = compile();
    await Promise.all([show(), show({}, Another)]);
    expect(useDrafts().of("room")).toBe("on my way");
  });

  it("is not let go of where the device has no room for it, nor added twice", async () => {
    held = [reply("on my way")];
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    await show();
    changed.value++;
    await settled();
    full.mockRestore();
    expect(useDrafts().of("room")).toBe("on my way");
    expect(held).toHaveLength(1);
    useDrafts().keep("room", "");
  });
});

describe("a conversation that was opened", () => {
  beforeEach(() => void vi.useFakeTimers({ shouldAdvanceTime: true }));
  afterEach(() => {
    vi.useRealTimers();
    opened.mockClear();
  });

  it("is said to be once it has been there for a moment", async () => {
    held = [];
    const wrapper = await show({ threadRoot: "$root" });
    expect(opened).not.toHaveBeenCalled();
    vi.advanceTimersByTime(2000);
    expect(opened.mock.calls).toEqual([["room", "$root"]]);

    // Come back to, and gone from for another.
    changed.value++;
    await settled();
    Object.assign(wrapper.given, { roomId: "another", draftKey: "another", threadRoot: undefined });
    await settled();
    vi.advanceTimersByTime(2000);
    expect(opened.mock.calls.slice(1)).toEqual([["another", undefined]]);
  });

  it("is not where it was left at once", async () => {
    await show();
    shown.pop()!();
    vi.advanceTimersByTime(2000);
    expect(opened).not.toHaveBeenCalled();
  });
});

describe("where nothing can be written", () => {
  it("is shown, and can be copied or deleted", async () => {
    held = [reply("one"), reply("two", { state: "unsure" })];
    const wrapper = await show({ usable: false });
    expect(useDrafts().of("room")).toBe("");
    expect(wrapper.text()).toContain("notification.actions.replyNotSent");
    expect(wrapper.text()).toContain("notification.actions.replyMaybeNotSent");
    expect(wrapper.text()).toContain("notification.actions.cannotWriteHere");

    const buttons = wrapper.buttons();
    buttons[0]!.click();
    expect(copy).toHaveBeenCalledWith("one");
    buttons[1]!.click();
    await settled();
    expect(held.map(({ text }) => text)).toEqual(["two"]);
    expect(wrapper.text()).not.toContain("one");
  });
});
