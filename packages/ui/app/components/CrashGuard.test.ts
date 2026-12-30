// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import * as crash from "../lib/crash";
import { compileComponent, settled } from "../lib/testing/compile";

/*
 * What is contained and what is left alone, against Vue itself. The browser
 * suite asks the same of the built application, where Vue names the kinds of
 * error differently.
 */

const translate = (key: string) =>
  key.split(".").reduce<unknown>((at, part) => (at as Record<string, unknown>)[part], en) as string;
for (const name of [
  "computed",
  "nextTick",
  "onErrorCaptured",
  "onMounted",
  "ref",
  "shallowRef",
  "useId",
  "useSlots",
  "useTemplateRef",
  "watch",
] as const)
  vi.stubGlobal(name, vue[name]);
const said: string[] = [];
const reload = vi.fn();
let brokenWords = false;
vi.stubGlobal("useI18n", () => ({
  $t: (key: string) => {
    if (brokenWords) throw new Error("no words");
    return translate(key);
  },
  $ts: translate,
}));
vi.stubGlobal("useNotice", () => ({ say: (text: string) => said.push(text) }));
vi.stubGlobal("useRuntimeConfig", () => ({ public: { version: "9.9.9" } }));
vi.stubGlobal("reloadNuxtApp", reload);

const here = (name: string) => join(import.meta.dirname, name);
const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const MoreDetails = compileComponent(here("ui/details/MoreDetails.vue"), {
  "lucide-vue-next": { ChevronRight: () => null },
});
const CrashPanel = compileComponent(here("CrashPanel.vue"), {
  "lucide-vue-next": { TriangleAlert: () => null },
  "#layers/ui/app/components/ui/spinner": { Spinner: () => vue.h("i", { "data-waiting": "" }) },
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/details": { MoreDetails },
  "#layers/ui/app/lib/crash": crash,
});
const CrashGuard = compileComponent(here("CrashGuard.vue"), {
  "#layers/ui/app/components/CrashPanel.vue": CrashPanel,
  "#layers/ui/app/lib/crash": crash,
});

let app: vue.App | undefined;
let unhandled: unknown[] = [];
const logged = vi.spyOn(console, "error").mockImplementation(() => {});

/** A guard round one part, with something beside it. */
function show(
  part: vue.Component,
  props: Record<string, unknown> = {},
  slots: Record<string, () => unknown> = {},
) {
  const root = document.body.appendChild(document.createElement("div"));
  const given = vue.reactive({ ...props });
  app = vue.createApp({
    render: () => [
      vue.h("i", "beside"),
      vue.h(CrashGuard, given, { default: () => vue.h(part), ...slots }),
    ],
  });
  app.config.errorHandler = (error) => void unhandled.push(error);
  app.config.warnHandler = () => {};
  app.mount(root);
  return { root, given };
}
const button = (root: HTMLElement, name: string) =>
  [...root.querySelectorAll("button")].find((each) => each.textContent?.trim() === name);

beforeEach(() => {
  said.length = 0;
  unhandled = [];
  brokenWords = false;
  reload.mockClear();
  logged.mockClear();
});
afterEach(() => {
  app?.unmount();
  document.body.innerHTML = "";
});

const broken = vue.ref(true);
beforeEach(() => void (broken.value = true));
const Drawing = vue.defineComponent(() => () => {
  if (broken.value) throw new Error("drawing");
  return vue.h("p", "drawn");
});
const SettingUp = vue.defineComponent(() => {
  if (broken.value) throw new Error("setting up");
  return () => vue.h("p", "drawn");
});
const Waiting = vue.defineComponent(async () => {
  await Promise.resolve();
  if (broken.value) throw new Error("waiting");
  return () => vue.h("p", "drawn");
});

describe("what fails", () => {
  it.each([
    ["while drawing", Drawing],
    ["while setting up", SettingUp],
  ])("%s has the panel in its place, and what is beside it stays", async (_, part) => {
    const { root } = show(part);
    await settled();
    expect(root.textContent).toContain("beside");
    expect(root.querySelector("[role=alert]")?.textContent).toContain("Something went wrong here");
    expect(root.textContent).toContain("9.9.9");
    expect(unhandled).toEqual([]);
    expect(logged).toHaveBeenCalled();
  });

  it("directly inside the guard is guarded as well, and drawn anew", async () => {
    const words = vue.ref<string | null>(null);
    const { root } = show(Drawing, {}, { default: () => vue.h("p", words.value!.toUpperCase()) });
    await settled();
    expect(root.querySelector("[role=alert]")).not.toBeNull();
    expect(unhandled).toEqual([]);
    words.value = "habari";
    button(root, "Try again")!.click();
    await settled();
    expect(root.textContent).toBe("besideHABARI");
    // And goes on following what it is made of.
    words.value = "nzuri";
    await settled();
    expect(root.textContent).toBe("besideNZURI");
  });

  it("while updating has the panel too", async () => {
    broken.value = false;
    const { root } = show(Drawing);
    expect(root.textContent).toContain("drawn");
    broken.value = true;
    await settled();
    expect(root.textContent).not.toContain("drawn");
    expect(root.querySelector("[role=alert]")).not.toBeNull();
  });

  it("after waiting does not leave what waits for it waiting", async () => {
    const root = document.body.appendChild(document.createElement("div"));
    const resolved = vi.fn();
    // One that fails at once, beside one that takes its time.
    const Slow = vue.defineComponent(async () => {
      await settled();
      await settled();
      return () => vue.h("p", "slow");
    });
    const inner = () =>
      vue.h(vue.Suspense, { suspensible: true }, () => vue.h("div", [vue.h(Waiting), vue.h(Slow)]));
    app = vue.createApp({
      render: () =>
        vue.h(vue.Suspense, { onResolve: resolved }, () =>
          vue.h("div", [vue.h(CrashGuard, null, { default: inner })]),
        ),
    });
    app.config.warnHandler = () => {};
    app.mount(root);
    await vi.waitUntil(() => resolved.mock.calls.length, 4000);
    await settled();
    expect(resolved).toHaveBeenCalled();
    expect(root.querySelector("[role=alert]")).not.toBeNull();
    broken.value = false;
    button(root, "Try again")!.click();
    await vi.waitUntil(() => root.textContent === "drawnslow", 4000);
  });
});

describe("what does not fail to draw", () => {
  it("leaves the screen as it is: a click, a watcher, a promise, a hook", async () => {
    const seen = vue.ref(0);
    const Part = vue.defineComponent(() => {
      vue.watch(seen, () => {
        throw new Error("watching");
      });
      vue.watch(seen, async () => {
        throw new Error("promised");
      });
      vue.onMounted(() => {
        throw new Error("mounted");
      });
      return () =>
        vue.h(
          "button",
          {
            onClick: () => {
              throw new Error("clicking");
            },
          },
          "press",
        );
    });
    const { root } = show(Part);
    button(root, "press")!.click();
    seen.value++;
    await settled();
    expect(button(root, "press")).toBeDefined();
    expect(root.querySelector("[role=alert]")).toBeNull();
    expect(unhandled.map(String)).toEqual([
      "Error: mounted",
      "Error: clicking",
      "Error: watching",
      "Error: promised",
    ]);
  });
});

describe("Try again", () => {
  it("draws the part anew, and shows the panel again if it still fails", async () => {
    const { root } = show(SettingUp);
    await settled();
    const before = logged.mock.calls.length;
    button(root, "Try again")!.click();
    await settled();
    expect(root.querySelectorAll("[role=alert]")).toHaveLength(1);
    expect(logged.mock.calls.length).toBeLessThan(before + 4);

    broken.value = false;
    button(root, "Try again")!.click();
    await settled();
    expect(root.textContent).toBe("besidedrawn");
  });

  it("shows that it is waiting, and draws the part whatever came of it", async () => {
    let refuse = (_: Error) => {};
    const onRetry = vi.fn(() => new Promise((_, reject) => (refuse = reject)));
    const { root } = show(SettingUp, { onRetry });
    await settled();
    broken.value = false;
    button(root, "Try again")!.click();
    await settled();
    const waiting = button(root, "Try again")!;
    expect(waiting.querySelector("[data-waiting]")).not.toBeNull();
    waiting.click();
    expect(onRetry).toHaveBeenCalledOnce();
    refuse(new Error("offline"));
    await settled();
    expect(root.textContent).toBe("besidedrawn");
  });

  it("does not lose the keyboard", async () => {
    const { root } = show(SettingUp);
    await settled();
    button(root, "Try again")!.focus();
    button(root, "Try again")!.click();
    await settled();
    expect(root.querySelector("[data-crash]")!.contains(document.activeElement)).toBe(true);
    broken.value = false;
    button(root, "Try again")!.click();
    await settled();
    expect(document.activeElement).not.toBe(document.body);
  });

  it("takes the keyboard only from what is gone", async () => {
    broken.value = false;
    const Field = vue.defineComponent(() => () => {
      if (broken.value) throw new Error("drawing");
      return vue.h("input");
    });
    const { root } = show(Field);
    root.querySelector("input")!.focus();
    broken.value = true;
    await settled();
    const panel = root.querySelector("[data-crash]")!;
    expect(document.activeElement).toBe(panel);
    expect(document.getElementById(panel.getAttribute("aria-labelledby")!)?.textContent).toBe(
      "Something went wrong here",
    );
  });
});

describe("another page", () => {
  it("clears it", async () => {
    const { root, given } = show(Drawing, { reset: "/a" });
    await settled();
    broken.value = false;
    given.reset = "/b";
    await settled();
    expect(root.textContent).toBe("besidedrawn");
  });
});

describe("a failure of the panel itself", () => {
  it("leaves plain words, and nothing beside it is lost", async () => {
    brokenWords = true;
    const onClose = vi.fn();
    const { root } = show(Drawing, { onClose });
    await settled();
    expect(root.textContent).toContain("beside");
    expect(root.textContent).toContain("Something went wrong here");
    expect(root.textContent).toContain("Kuna hitilafu hapa");
    expect(unhandled).toEqual([]);
    button(root, "Close / Funga")!.click();
    expect(onClose).toHaveBeenCalledOnce();
  });
});

describe("what somebody opened", () => {
  it("closes and says so, and can be opened again", async () => {
    const open = vue.ref(true);
    const Opened = vue.defineComponent(() => () => (open.value ? vue.h(SettingUp) : null));
    const { root } = show(Opened, { away: true, onFailed: () => (open.value = false) });
    await settled();
    expect(root.textContent).toBe("beside");
    expect(said).toEqual(["That could not be opened. Try again."]);
    broken.value = false;
    open.value = true;
    await settled();
    expect(root.textContent).toBe("besidedrawn");
  });

  it("is not drawn over and over where closing it does not help", async () => {
    show(SettingUp, { away: true, onFailed: () => {} });
    await settled();
    await settled();
    expect(said).toHaveLength(1);
  });

  it("can be opened again though it failed closed as well", async () => {
    broken.value = false;
    const { root, given } = show(Drawing, {
      away: true,
      reset: true,
      onFailed: () => (given.reset = false),
    });
    await settled();
    broken.value = true;
    await settled();
    await settled();
    expect(said).toHaveLength(1);
    broken.value = false;
    given.reset = true;
    await settled();
    expect(root.textContent).toBe("besidedrawn");
  });

  it("says nothing where whoever hears of it answers it at once", async () => {
    const onFailed = vi.fn();
    show(SettingUp, { away: true, quiet: true, onFailed });
    await settled();
    expect(onFailed).toHaveBeenCalled();
    expect(said).toEqual([]);
  });

  it("stays away until the page changes where nobody can close it", async () => {
    const { root, given } = show(Drawing, { away: true, reset: "/a" });
    await settled();
    await settled();
    expect(root.textContent).toBe("beside");
    // Nobody opened it, so it is not said to have been; and once, on however
    // many pages it fails.
    given.reset = "/b";
    await settled();
    expect(said).toEqual(["Something went wrong here. The rest of Baraza still works."]);
    broken.value = false;
    given.reset = "/c";
    await settled();
    expect(root.textContent).toBe("besidedrawn");
    // Drawn since, it is something new that fails: another call, another file.
    broken.value = true;
    await settled();
    expect(said).toHaveLength(2);
  });
});

describe("a file that could not be fetched", () => {
  const unreachable = () =>
    vue.defineAsyncComponent(() => Promise.reject(new Error("Failed to fetch")));

  it("does not take the page it was a part of, and is mentioned", async () => {
    const Lazy = unreachable();
    const { root } = show(() => [vue.h("b", "page"), vue.h(Lazy)]);
    await settled();
    expect(root.textContent).toBe("besidepage");
    expect(said).toEqual(["This part could not be loaded. Check your connection and try again."]);
  });

  it("is said in the place of a panel, which offers to reload the second time", async () => {
    const { root } = show(unreachable(), { fetched: true });
    await settled();
    expect(root.querySelector("[role=alert]")?.textContent).toContain("Check your connection");
    button(root, "Try again")!.click();
    await settled();
    button(root, "Reload")!.click();
    expect(reload).toHaveBeenCalledOnce();
  });

  it("is mentioned where nothing stands in its place either", async () => {
    const { root, given } = show(unreachable(), { away: true, reset: "/a" });
    await settled();
    expect(root.textContent).toBe("beside");
    // Once, however many pages somebody goes to.
    given.reset = "/b";
    await settled();
    expect(said).toEqual(["This part could not be loaded. Check your connection and try again."]);
  });

  it("has a panel as soon as it is wanted after all", async () => {
    const { root, given } = show(unreachable(), { away: true, fetched: true });
    await settled();
    expect(root.textContent).toBe("beside");
    given.away = false;
    await settled();
    expect(root.querySelector("[role=alert]")?.textContent).toContain("Check your connection");
    expect(button(root, "Try again")).toBeDefined();
  });
});

describe("a line of a conversation", () => {
  it("leaves a line, and is never announced", async () => {
    const { root } = show(Drawing, { line: true });
    await settled();
    expect(root.textContent).toBe("besideThis message could not be shown.");
    expect(root.querySelector("[role], button")).toBeNull();
    // Over somebody's own picture it has the ground the other lines have.
    expect(root.querySelector("[data-on-ground]")?.textContent).toContain("could not be shown");
  });
});
