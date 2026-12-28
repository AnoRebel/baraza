// @vitest-environment jsdom
import { createRequire } from "node:module";
import { join } from "node:path";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import type { Settings, State } from "#bindings/updater/models";
import * as quietMoment from "#layers/ui/app/composables/useQuietMoment";
import { compileComponent } from "#layers/ui/app/lib/testing/compile";
import * as whatsNew from "#layers/ui/app/lib/whats-new";
import en from "#layers/ui/locales/en.json";

/*
 * A new version, from Go's word that there is one to the answer Go is given:
 * the window as every page shows it, and the Updates page beside it.
 */

const { heard, opened, go } = vi.hoisted(() => ({
  heard: new Map<string, Set<(event: { data?: unknown }) => void>>(),
  opened: [] as string[],
  go: {
    UpdateState: vi.fn(),
    UpdateSettings: vi.fn(),
    SetUpdateSettings: vi.fn(),
    CheckForUpdate: vi.fn(),
    DownloadUpdate: vi.fn(),
    InstallUpdate: vi.fn(),
    DiscardUpdate: vi.fn(),
    LaterUpdate: vi.fn(),
    SkipUpdate: vi.fn(),
  },
}));
vi.mock("@wailsio/runtime", () => ({
  Browser: { OpenURL: async (url: string) => void opened.push(url) },
  Events: {
    On(name: string, handler: (event: { data?: unknown }) => void) {
      if (!heard.has(name)) heard.set(name, new Set());
      heard.get(name)!.add(handler);
      return () => heard.get(name)!.delete(handler);
    },
  },
}));
vi.mock("#bindings/updater", () => ({ Service: go }));
const say = (event: string, data?: unknown) => heard.get(event)?.forEach((hear) => hear({ data }));

const states = new Map<string, vue.Ref>();
const translate = (key: string, values: Record<string, string> = {}) => {
  const found = key
    .split(".")
    .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en);
  return String(found ?? key).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!);
};
const globals = {
  ...Object.fromEntries(
    [
      "ref",
      "computed",
      "watch",
      "useTemplateRef",
      "useId",
      "onMounted",
      "onBeforeUnmount",
      "onScopeDispose",
    ].map((name) => [name, vue[name as keyof typeof vue]]),
  ),
  useI18n: () => ({ $t: translate, $ts: translate, $getLocale: () => "en" }),
  useState: (name: string, initial: () => unknown) => {
    if (!states.has(name)) states.set(name, vue.ref(initial()));
    return states.get(name);
  },
  useRouter: () => ({ back: () => {} }),
  useHead: () => {},
  defineNuxtPlugin: (plugin: () => void) => plugin,
};
for (const [name, value] of Object.entries(globals)) vi.stubGlobal(name, value);

const updates = await import("~/composables/useUpdates");
const { menuEvents } = await import("~/lib/menu-events");
const models = await import("#bindings/updater/models");
vi.stubGlobal("useUpdates", updates.useUpdates);
const { default: sendLinksOut } = await import("~/plugins/links.client");
(sendLinksOut as unknown as () => void)();

const app = join(import.meta.dirname, "..");
const layer = join(app, "../../../../packages/ui");
const theirs = createRequire(join(layer, "package.json"));
const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const shared = (name: string, imports = {}) =>
  compileComponent(join(layer, "app/components", name), {
    "#layers/ui/app/lib/whats-new": whatsNew,
    ...imports,
  });
const icon = { ArrowLeft: () => null, ChevronRight: () => null };
const ui = {
  "@wailsio/runtime": await import("@wailsio/runtime"),
  "lucide-vue-next": icon,
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/details": {
    MoreDetails: shared("ui/details/MoreDetails.vue", { "lucide-vue-next": icon }),
  },
  "~/lib/menu-events": { menuEvents },
  "#bindings/updater/models": models,
};
const components = {
  NewsList: shared("NewsList.vue"),
  UpdateNews: shared("UpdateNews.vue", {
    "@vueuse/core": await import(theirs.resolve("@vueuse/core")),
    "reka-ui": await import(theirs.resolve("reka-ui")),
    "#layers/ui/app/composables/useQuietMoment": quietMoment,
  }),
  UpdateProgress: compileComponent(join(app, "components/UpdateProgress.vue"), ui),
};
const UpdateOffer = compileComponent(join(app, "components/UpdateOffer.vue"), ui);
const UpdatesPage = compileComponent(join(app, "pages/updates.vue"), ui);

const news = (version: string, line: string) => ({
  version,
  date: "2027-01-15",
  en: { new: [line], better: null, fixed: null },
  sw: { new: [line], better: null, fixed: null },
});
/** What Go would say, and is asked again after everything that may change it. */
let now: State;
let settings: Settings;
const found = (version: string, more: Partial<State> = {}): State => ({
  enabled: true,
  selfUpdate: true,
  current: "0.2.0",
  available: version,
  ready: false,
  checking: false,
  offer: true,
  news: [news(version, `New in ${version}.`)],
  ...more,
});

let shown: vue.App[] = [];
// A second of quiet, and then the window is drawn.
const settled = () => vi.advanceTimersByTimeAsync(1_300);
async function show(component: vue.Component) {
  const page = vue.createApp(component);
  for (const [name, each] of Object.entries(components)) page.component(name, each);
  page.mount(document.body.appendChild(document.createElement("div")));
  shown.push(page);
  await settled();
}
const offer = () => document.querySelector<HTMLElement>("[data-update-news]");
const buttons = () => [...offer()!.querySelectorAll<HTMLElement>("button, a.btn")];
const labels = () => buttons().map((each) => each.textContent!.trim());
const press = async (label: string) => {
  buttons()
    .find((each) => each.textContent!.trim() === label)!
    .click();
  await vi.advanceTimersByTimeAsync(10);
};
const escape = async () => {
  document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  await vi.advanceTimersByTimeAsync(10);
};
/** A download that ends when it is told how. */
function downloading() {
  let end!: (state: State) => void;
  go.DownloadUpdate.mockImplementationOnce(() => new Promise((done) => (end = done)));
  return async (state: Partial<State>) => {
    now = { ...now, ...state };
    end(now);
    await vi.advanceTimersByTimeAsync(10);
  };
}

beforeEach(() => {
  vi.useFakeTimers();
  states.clear();
  opened.length = 0;
  now = found("0.3.0");
  settings = { onLaunch: true, every: models.Interval.Daily, download: false };
  for (const each of Object.values(go)) each.mockReset().mockResolvedValue(undefined);
  go.UpdateState.mockImplementation(async () => now);
  go.UpdateSettings.mockImplementation(async () => settings);
  const answered = async (version: string) => {
    if (version === now.available) now = { ...now, offer: false };
  };
  go.LaterUpdate.mockImplementation(answered);
  go.SkipUpdate.mockImplementation(answered);
});
afterEach(() => {
  for (const page of shown) page.unmount();
  shown = [];
  document.body.innerHTML = "";
  vi.useRealTimers();
});

describe("when it comes", () => {
  it("shows what was offered before the page was there", async () => {
    await show(UpdateOffer);
    expect(offer()!.textContent).toContain("Baraza 0.3 is ready");
    expect(offer()!.textContent).toContain("New in 0.3.0.");
    expect(labels()).toEqual(["Skip this version", "Later", "Update now"]);
  });

  it("comes when Go says so, and not before", async () => {
    now = found("0.3.0", { offer: false });
    await show(UpdateOffer);
    expect(offer()).toBeNull();

    now = found("0.3.0");
    say(menuEvents.updateOffered);
    await settled();
    expect(offer()).not.toBeNull();
  });

  it("says nothing of a check that failed", async () => {
    now = found("0.3.0", { problem: "dial tcp: no route to host" });
    await show(UpdateOffer);
    expect(offer()!.textContent).not.toContain("no route");
    expect(offer()!.querySelector("[role=alert]")).toBeNull();
  });
});

describe("Update now", () => {
  it("downloads, says how far it is, and then offers to restart", async () => {
    await show(UpdateOffer);
    const end = downloading();
    await press("Update now");
    expect(labels()).toEqual(["Later", "Update now"]);
    expect(offer()!.textContent).toContain("Starting the download");

    say("wails:updater:download-progress", [
      { written: 50_000_000, total: 100_000_000, rate: 5_000_000 },
    ]);
    await vi.advanceTimersByTimeAsync(10);
    expect(offer()!.textContent).toContain("50.0 of 100.0 MB");
    expect(offer()!.querySelector("[role=progressbar]")!.getAttribute("aria-valuenow")).toBe("50");
    await escape();
    expect(go.LaterUpdate).not.toHaveBeenCalled();

    say("wails:updater:update-ready");
    await end({ ready: true });
    expect(labels()).toEqual(["Skip this version", "Later", "Restart and update"]);
    expect(offer()!.querySelector("[role=progressbar]")).toBeNull();
    expect(go.InstallUpdate).not.toHaveBeenCalled();

    await press("Restart and update");
    expect(go.InstallUpdate).toHaveBeenCalledOnce();
    expect(offer()!.textContent).toContain("restarting");
  });

  it("is not needed for what was downloaded already", async () => {
    now = found("0.3.0", { ready: true });
    await show(UpdateOffer);
    expect(labels()).toContain("Restart and update");
    expect(labels()).not.toContain("Update now");
  });

  it("shows a download that began by itself, and what came of it", async () => {
    await show(UpdateOffer);
    say("wails:updater:download-progress", [{ written: 1, total: 4, rate: 1 }]);
    await vi.advanceTimersByTimeAsync(10);
    expect(offer()!.querySelector("[role=progressbar]")!.getAttribute("aria-valuenow")).toBe("25");
    expect(labels()).not.toContain("Skip this version");

    now = { ...now, ready: true };
    say("wails:updater:update-ready");
    await vi.advanceTimersByTimeAsync(10);
    expect(labels()).toContain("Restart and update");
    expect(go.DownloadUpdate).not.toHaveBeenCalled();
  });

  it("shows a download that began by itself and failed, without a word of failure", async () => {
    await show(UpdateOffer);
    say("wails:updater:download-progress", [{ written: 1, total: 4, rate: 1 }]);
    await vi.advanceTimersByTimeAsync(10);
    now = { ...now, problem: "updater: HTTP 502" };
    say("wails:updater:error", [{ message: "HTTP 502" }]);
    await vi.advanceTimersByTimeAsync(10);
    expect(offer()!.querySelector("[role=progressbar]")).toBeNull();
    // Nobody here asked for it. They can still ask.
    expect(offer()!.querySelector("[role=alert]")).toBeNull();
    expect(labels()).toEqual(["Skip this version", "Later", "Update now"]);
    await press("Update now");
    expect(go.DownloadUpdate).toHaveBeenCalledOnce();
  });

  it("tells a screen reader of each stage once, and not of every megabyte", async () => {
    await show(UpdatesPage);
    await show(UpdateOffer);
    const said = async () => {
      await vi.advanceTimersByTimeAsync(10);
      return [...document.querySelectorAll("[role=status], [aria-live]")]
        .map((each) => each.textContent!.trim())
        .filter(Boolean);
    };
    expect(await said()).toEqual([]);
    const end = downloading();
    await press("Update now");
    expect(await said()).toEqual(["Starting the download…"]);
    for (const written of [10_000_000, 20_000_000]) {
      say("wails:updater:download-progress", [{ written, total: 100_000_000, rate: 1 }]);
      expect(await said()).toEqual(["Starting the download…"]);
    }
    expect(document.querySelectorAll("[role=progressbar]")).toHaveLength(2);
    say("wails:updater:verifying");
    expect(await said()).toEqual(["Checking it was signed by Baraza…"]);
    await end({ ready: true });
    expect(await said()).toEqual([]);
    await press("Restart and update");
    expect(await said()).toEqual(["Putting it in place and restarting…"]);
    expect(offer()!.querySelector("[role=status]")!.textContent).toContain("restarting");
  });

  it("says that it failed, with why folded away, and can be pressed again", async () => {
    await show(UpdateOffer);
    let end = downloading();
    await press("Update now");
    await end({ problem: "updater: HTTP 502" });
    const alert = offer()!.querySelector("[role=alert]")!;
    expect(alert.querySelector("p")!.textContent).toBe("The update could not be downloaded.");
    expect(alert.querySelector("details")!.textContent).toContain("HTTP 502");
    // "More details" is the link to the version's own page.
    expect(alert.querySelector("summary")!.textContent!.trim()).toBe("What went wrong");

    end = downloading();
    await press("Update now");
    expect(offer()!.querySelector("[role=alert]")).toBeNull();
    await end({ ready: true, problem: "" });
    expect(labels()).toContain("Restart and update");
  });

  it("is offered again where a newer version was found meanwhile", async () => {
    await show(UpdateOffer);
    const end = downloading();
    await press("Update now");
    await end({ ...found("0.4.0"), problem: "" });
    await settled();
    expect(offer()!.textContent).toContain("Baraza 0.4 is ready");
    expect(offer()!.querySelector("[role=alert]")).toBeNull();
    expect(labels()).toContain("Update now");
  });
});

describe("Restart and update", () => {
  it("says so where it could not be installed", async () => {
    now = found("0.3.0", { ready: true });
    go.InstallUpdate.mockRejectedValueOnce(new Error("updater: permission denied"));
    await show(UpdateOffer);
    await press("Restart and update");
    const alert = offer()!.querySelector("[role=alert]")!;
    expect(alert.querySelector("p")!.textContent).toBe("The update could not be installed.");
    expect(alert.querySelector("details")!.textContent).toContain("permission denied");
    expect(labels()).toContain("Restart and update");
  });
});

describe("putting it off", () => {
  it.each([
    ["Later", "LaterUpdate"],
    ["Skip this version", "SkipUpdate"],
  ] as const)("%s tells Go which version", async (label, method) => {
    await show(UpdateOffer);
    await press(label);
    expect(go[method]).toHaveBeenCalledExactlyOnceWith("0.3.0");
    expect(offer()).toBeNull();
  });

  it("is what Escape does", async () => {
    await show(UpdateOffer);
    await escape();
    expect(go.LaterUpdate).toHaveBeenCalledExactlyOnceWith("0.3.0");
    expect(offer()).toBeNull();
  });

  it("lets a download go on", async () => {
    await show(UpdateOffer);
    const end = downloading();
    await press("Update now");
    await press("Later");
    expect(offer()).toBeNull();
    await end({ ready: true });
    expect(offer()).toBeNull();

    // Asked again tomorrow.
    now = { ...now, offer: true };
    say(menuEvents.updateOffered);
    await settled();
    expect(labels()).toContain("Restart and update");
  });

  it("puts away what went wrong as well", async () => {
    await show(UpdateOffer);
    const end = downloading();
    await press("Update now");
    await end({ problem: "updater: HTTP 502" });
    await press("Later");

    now = { ...now, offer: true };
    say(menuEvents.updateOffered);
    await settled();
    expect(offer()!.querySelector("[role=alert]")).toBeNull();
  });
});

describe("another version in its place", () => {
  it("is shown, and takes no press meant for the one before", async () => {
    await show(UpdateOffer);
    now = found("0.4.0");
    say(menuEvents.updateOffered);
    await vi.advanceTimersByTimeAsync(10);
    expect(offer()!.textContent).toContain("Baraza 0.4 is ready");
    expect(offer()!.textContent).toContain("New in 0.4.0.");
    for (const label of labels()) await press(label);
    await escape();
    expect(go.LaterUpdate).not.toHaveBeenCalled();
    expect(go.SkipUpdate).not.toHaveBeenCalled();
    expect(go.DownloadUpdate).not.toHaveBeenCalled();

    await settled();
    await press("Later");
    expect(go.LaterUpdate).toHaveBeenCalledExactlyOnceWith("0.4.0");
  });

  it.each([
    ["Update now", false],
    ["Restart and update", true],
  ])("is not what %s acts on before it is shown", async (label, ready) => {
    now = found("0.3.0", { ready });
    await show(UpdateOffer);
    now = found("0.4.0", { ready });
    await press(label);
    expect(go.DownloadUpdate).not.toHaveBeenCalled();
    expect(go.InstallUpdate).not.toHaveBeenCalled();
    expect(offer()!.textContent).toContain("Baraza 0.4 is ready");
  });
});

describe("links", () => {
  const page = "https://github.com/AnoRebel/baraza/releases/tag/v0.3.0";

  it("gives a copy that cannot update itself the page to download from", async () => {
    now = found("0.3.0", { selfUpdate: false });
    await show(UpdateOffer);
    expect(labels()).toEqual(["Skip this version", "Later", "Open the download page"]);
    await press("Open the download page");
    expect(opened).toEqual([page]);
  });

  it("opens more details in the system browser", async () => {
    await show(UpdateOffer);
    const link = [...offer()!.querySelectorAll("a")].find((a) => a.textContent!.includes("More"))!;
    link.click();
    expect(opened).toEqual([page]);
  });
});

describe("the Updates page", () => {
  it("shows the same words", async () => {
    now = found("0.4.0", {
      offer: false,
      news: [news("0.3.0", "New in 0.3.0."), news("0.4.0", "New in 0.4.0.")],
    });
    await show(UpdatesPage);
    const headings = [...document.querySelectorAll("h2, h3, h4")].map((h) => h.textContent!.trim());
    expect(headings.slice(0, 5)).toEqual(["What's new", "Baraza 0.4", "New", "Baraza 0.3", "New"]);
    expect(document.body.textContent).toContain("New in 0.3.0.");
  });

  it("names its buttons as the window does", async () => {
    now = found("0.3.0", { offer: false });
    await show(UpdatesPage);
    const names = () =>
      [...document.querySelectorAll("button, a.btn")].map((each) => each.textContent!.trim());
    expect(names()).toContain("Update now");
    now = { ...now, ready: true };
    say("wails:updater:update-ready");
    await vi.advanceTimersByTimeAsync(10);
    expect(names()).toContain("Restart and update");
    now = { ...now, ready: false, selfUpdate: false };
    say("wails:updater:update-ready");
    await vi.advanceTimersByTimeAsync(10);
    expect(names()).toContain("Open the download page");
  });

  it("tells a screen reader of a stage where no window does", async () => {
    now = found("0.3.0", { offer: false });
    await show(UpdatesPage);
    await show(UpdateOffer);
    say("wails:updater:verifying");
    await vi.advanceTimersByTimeAsync(10);
    expect(document.querySelector("[role=status]")!.textContent).toContain("signed by Baraza");
  });

  it("does not say there is nothing newer after a check that failed", async () => {
    now = found("", { offer: false, news: [] });
    await show(UpdatesPage);
    expect(document.body.textContent).toContain("No newer version.");
    go.CheckForUpdate.mockImplementation(
      async () => (now = { ...now, problem: "dial tcp: no route to host" }),
    );
    [...document.querySelectorAll("button")]
      .find((each) => each.textContent!.trim() === "Check now")!
      .click();
    await vi.advanceTimersByTimeAsync(10);
    expect(document.body.textContent).toContain("no route to host");
    expect(document.body.textContent).not.toContain("No newer version.");
  });

  it.each([
    ["checking after starting", 0, "onLaunch"],
    ["downloading by itself", 1, "download"],
  ] as const)("switches off %s under Only when I ask", async (_, at, field) => {
    settings.download = true;
    await show(UpdatesPage);
    const box = () => document.querySelectorAll<HTMLInputElement>("input[type=checkbox]")[at]!;
    expect([box().checked, box().disabled]).toEqual([true, false]);
    expect(document.body.textContent).not.toContain("Not used while");

    go.SetUpdateSettings.mockImplementation(async (next: Settings) => void (settings = next));
    [...document.querySelectorAll("button")]
      .find((each) => each.textContent!.trim() === "Only when I ask")!
      .click();
    await vi.advanceTimersByTimeAsync(10);
    expect([box().checked, box().disabled]).toEqual([false, true]);
    expect(box().closest("label")!.textContent).toContain(
      "Not used while “Only when I ask” is chosen.",
    );
    expect(settings[field]).toBe(true);
  });
});
