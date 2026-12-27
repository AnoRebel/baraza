// @vitest-environment jsdom
import { join } from "node:path";

import * as vueuse from "@vueuse/core";
import * as reka from "reka-ui";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import sw from "../../locales/sw.json";
import * as quietMoment from "../composables/useQuietMoment";
import { compileComponent } from "../lib/testing/compile";
import * as whatsNew from "../lib/whats-new";

/*
 * The window that says what is new, mounted: what it says and in which order,
 * and when it comes and goes.
 */

const NEWS: whatsNew.VersionNews[] = [
  {
    version: "0.3.0",
    date: "2027-01-15",
    en: { new: ["A knocking sound."], better: null, fixed: ["Your phone stops ringing."] },
    sw: { new: ["Sauti ya hodi."], better: null, fixed: [] },
  },
];

let language: "en" | "sw";
const translate = (key: string, values: Record<string, string> = {}) => {
  const found = key
    .split(".")
    .reduce<unknown>(
      (at, part) => (at as Record<string, unknown> | undefined)?.[part],
      language === "sw" ? sw : en,
    );
  return String(found ?? key).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!);
};

let app: vue.App | undefined;
let later: ReturnType<typeof vi.fn>;
const component = compileComponent(join(import.meta.dirname, "UpdateNews.vue"), {
  "@vueuse/core": vueuse,
  "reka-ui": reka,
  "#layers/ui/app/composables/useQuietMoment": quietMoment,
  "#layers/ui/app/lib/whats-new": whatsNew,
});
const list = compileComponent(join(import.meta.dirname, "NewsList.vue"), {
  "#layers/ui/app/lib/whats-new": whatsNew,
});
/** Whether it is busy, which here disables the button that was pressed. */
const busy = vue.ref(false);
async function mount(props: Record<string, unknown> = {}) {
  app = vue.createApp({
    render: () =>
      vue.h(
        component,
        { version: "0.3.0", news: NEWS, busy: busy.value, onLater: later, ...props },
        {
          progress: () => vue.h("p", "Halfway"),
          buttons: () => vue.h("button", { id: "go", disabled: busy.value }, "Go"),
        },
      ),
  });
  app.component("NewsList", list);
  app.mount(document.body.appendChild(document.createElement("div")));
  await settled();
}

// A second of quiet, and then the window is drawn and the keyboard moves.
const settled = () => vi.advanceTimersByTimeAsync(1_300);
const news = () => document.querySelector<HTMLElement>("[data-update-news]");
const headings = () =>
  [...news()!.querySelectorAll("h2, h3, h4")].map(
    (each) => `${each.tagName} ${each.textContent!.trim()}`,
  );
const escape = (repeat = false) =>
  document.body.dispatchEvent(
    new KeyboardEvent("keydown", { key: "Escape", bubbles: true, repeat }),
  );

beforeEach(() => {
  vi.useFakeTimers();
  language = "en";
  busy.value = false;
  later = vi.fn();
  document.body.innerHTML = "<main><textarea></textarea><button id=before>Before</button></main>";
  for (const name of ["ref", "computed", "useTemplateRef", "useId", "watch"])
    vi.stubGlobal(name, vue[name as keyof typeof vue]);
  vi.stubGlobal("useI18n", () => ({
    $t: translate,
    $ts: translate,
    $getLocale: () => language,
  }));
});
afterEach(() => {
  app?.unmount();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("what it says", () => {
  it("names the version, and leaves out groups with nothing in them", async () => {
    await mount();
    expect(headings()).toEqual(["H2 Baraza 0.3 is ready", "H3 New", "H3 Fixed"]);
    expect(news()!.textContent).toContain("A knocking sound.");
    expect(news()!.textContent).toContain("Halfway");
    expect(news()!.querySelector("#go")).not.toBeNull();
  });

  it("has a heading for each of several versions, newest first", async () => {
    const older = { ...NEWS[0]!, version: "0.2.1", en: { new: ["A new name."] }, sw: {} };
    await mount({ news: [older, NEWS[0]] });
    expect(headings()).toEqual([
      "H2 Baraza 0.3 is ready",
      "H3 Baraza 0.3",
      "H4 New",
      "H4 Fixed",
      "H3 Baraza 0.2.1",
      "H4 New",
    ]);
  });

  it("is in Swahili for somebody who reads Baraza in it", async () => {
    language = "sw";
    await mount();
    expect(headings()).toEqual(["H2 Baraza 0.3 lipo tayari", "H3 Mapya", "H3 Yaliyorekebishwa"]);
    expect(news()!.textContent).toContain("Sauti ya hodi.");
    expect(news()!.textContent).toContain("Your phone stops ringing.");
  });

  it("shows words as they were written", async () => {
    await mount({ news: [{ ...NEWS[0], en: { new: ["<b>Bold</b> and **bold**"] } }] });
    expect(news()!.textContent).toContain("<b>Bold</b> and **bold**");
    expect(news()!.querySelector("b")).toBeNull();
  });

  it.each([[undefined], [null], [[]]])(
    "says a version is ready when its words are %s",
    async (none) => {
      await mount({ news: none });
      expect(headings()).toEqual(["H2 Baraza 0.3 is ready"]);
      expect(news()!.textContent).toContain("A new version is ready.");
      expect(news()!.querySelector("a")).toBeNull();
    },
  );

  it("leads to more where it is given an address", async () => {
    await mount({ news: null, more: "https://baraza.example/more" });
    const link = news()!.querySelector("a")!;
    expect(link.textContent!.trim()).toBe("More details");
    expect(link.href).toBe("https://baraza.example/more");
  });
});

describe("putting it off", () => {
  it("is what Escape does", async () => {
    await mount();
    escape();
    expect(later).toHaveBeenCalledOnce();
  });

  it("is not done by an Escape still held from closing something else", async () => {
    await mount();
    escape(true);
    expect(later).not.toHaveBeenCalled();
  });

  it("is what pressing outside it does, unless it is busy", async () => {
    await mount();
    news()!.parentElement!.click();
    expect(later).toHaveBeenCalledOnce();
    news()!.click();
    expect(later).toHaveBeenCalledOnce();

    app!.unmount();
    await settled();
    await mount({ busy: true });
    news()!.parentElement!.click();
    expect(later).toHaveBeenCalledOnce();
  });

  it("cannot be done before it is there", async () => {
    document.body.insertAdjacentHTML("beforeend", '<div role="dialog"></div>');
    await mount();
    escape();
    expect(later).not.toHaveBeenCalled();
  });
});

describe("the keyboard", () => {
  it("starts on the window, and goes back after", async () => {
    document.querySelector<HTMLElement>("#before")!.focus();
    await mount();
    expect(document.activeElement).toBe(news());

    app!.unmount();
    app = undefined;
    await settled();
    expect(document.activeElement!.id).toBe("before");
  });
});

describe("the keyboard while it is busy", () => {
  it("stays in the window when the button pressed can no longer be", async () => {
    await mount();
    const go = document.querySelector<HTMLButtonElement>("#go")!;
    go.focus();
    busy.value = true;
    await settled();
    expect(go.disabled).toBe(true);
    expect(document.activeElement).toBe(news());
  });

  it("is left where it is on anything else", async () => {
    await mount({ more: "https://baraza.example/more" });
    const link = news()!.querySelector("a")!;
    link.focus();
    busy.value = true;
    await settled();
    expect(document.activeElement).toBe(link);
  });
});

describe("waiting for a quiet moment", () => {
  it("lets a second go by after whatever was open", async () => {
    document.body.insertAdjacentHTML("beforeend", '<div role="dialog"></div>');
    const open = document.body.lastElementChild!;
    await mount();
    open.remove();
    await vi.advanceTimersByTimeAsync(800);
    expect(news()).toBeNull();

    // One thing after another: the second begins again.
    document.body.append(open);
    await vi.advanceTimersByTimeAsync(100);
    open.remove();
    await vi.advanceTimersByTimeAsync(800);
    expect(news()).toBeNull();
    await vi.advanceTimersByTimeAsync(400);
    expect(news()).not.toBeNull();
  });

  it.each([
    ["a call", "<div data-call-window></div>"],
    ["a tour", '<div class="driver-popover"></div>'],
    ["another dialog", '<div role="dialog"></div>'],
  ])("comes only after %s", async (_, markup) => {
    document.body.insertAdjacentHTML("beforeend", markup);
    const open = document.body.lastElementChild!;
    await mount();
    expect(news()).toBeNull();

    open.remove();
    await settled();
    expect(news()).not.toBeNull();
  });

  it("comes only after somebody has finished typing", async () => {
    const box = document.querySelector("textarea")!;
    box.focus();
    box.value = "Habari";
    await mount();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(news()).toBeNull();

    box.blur();
    await settled();
    expect(news()).not.toBeNull();
  });

  it("stays when a call starts", async () => {
    await mount();
    document.body.insertAdjacentHTML("beforeend", "<div data-call-window></div>");
    await settled();
    expect(news()).not.toBeNull();
  });

  // On a desktop the menu opens one over it, whatever is on the page.
  it("makes way for another dialog, and comes back after it", async () => {
    await mount();
    document.body.insertAdjacentHTML("beforeend", '<div role="dialog"></div>');
    const other = document.body.lastElementChild!;
    await settled();
    expect(news()).toBeNull();
    expect(later).not.toHaveBeenCalled();

    other.remove();
    await settled();
    expect(news()).not.toBeNull();
  });

  it("makes way for somebody calling, and comes back after the call", async () => {
    await mount();
    document.body.insertAdjacentHTML("beforeend", '<div role="alertdialog"></div>');
    const ringing = document.body.lastElementChild!;
    await settled();
    expect(news()).toBeNull();
    expect(later).not.toHaveBeenCalled();

    // Answered: the ring ends at once, and the call is there only when the
    // microphone and the server have answered.
    document.body.insertAdjacentHTML("beforeend", "<span data-call-joining></span>");
    const joining = document.body.lastElementChild!;
    ringing.remove();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(news()).toBeNull();

    document.body.insertAdjacentHTML("beforeend", "<div data-call-window></div>");
    const call = document.body.lastElementChild!;
    joining.remove();
    await settled();
    expect(news()).toBeNull();

    call.remove();
    await settled();
    expect(news()).not.toBeNull();
  });
});
