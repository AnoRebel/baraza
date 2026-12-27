// @vitest-environment jsdom
import { join } from "node:path";

import type { CallRing } from "@baraza/types";
import * as icons from "lucide-vue-next";
import * as vue from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import en from "../../../locales/en.json";
import * as names from "../../lib/names";
import { compileComponent } from "../../lib/testing/compile";
import * as utils from "../../lib/utils";

/*
 * What the Linux app shows where calls do not work yet: why, and never a way
 * to answer that would fail. Mounted, because which buttons are there is the
 * whole of it.
 */

const HERE = import.meta.dirname;
const WORDS = "Calls don't work in the Linux app yet. Open Baraza in a browser to call.";
const unsupported = vue.ref<string | null>("linux");
const decline = vi.fn();

const translate = (key: string) => {
  const found = key
    .split(".")
    .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en);
  return typeof found === "string" ? found : key;
};

const ring: CallRing = {
  call: "call",
  roomId: "room",
  roomName: "",
  kind: "direct",
  from: { userId: "u", username: "amina", displayName: "Amina", address: "amina@one.example" },
};

let app: vue.App | undefined;
function mount(name: string, props: Record<string, unknown> = {}) {
  const Button = compileComponent(join(HERE, "..", "ui", "button", "Button.vue"), {
    "#layers/ui/app/lib/utils": utils,
  });
  const component = compileComponent(join(HERE, `${name}.vue`), {
    "lucide-vue-next": icons,
    "#layers/ui/app/lib/names": names,
    "#layers/ui/app/components/ui/avatar": { Avatar: () => null },
    "#layers/ui/app/components/ui/button": { Button },
  });
  const root = document.body.appendChild(document.createElement("div"));
  app = vue.createApp(component, props);
  app.mount(root);
  return root;
}
const button = (root: HTMLElement, name: string) =>
  [...root.querySelectorAll("button")].find(
    (each) => (each.getAttribute("aria-label") ?? each.textContent!.trim()) === name,
  );

beforeEach(() => {
  unsupported.value = "linux";
  decline.mockClear();
  for (const name of ["ref", "computed", "useTemplateRef", "watchEffect", "onBeforeUnmount"])
    vi.stubGlobal(name, vue[name as keyof typeof vue]);
  vi.stubGlobal("useI18n", () => ({ $t: translate, $ts: translate }));
  vi.stubGlobal("useCall", () => ({ unsupported, joined: vue.ref(false), decline }));
  vi.stubGlobal("useMovable", () => ({
    isDragging: vue.ref(false),
    nudge: () => {},
    style: {},
    corner: "",
  }));
  vi.stubGlobal("useRingtones", () => ({
    ring: () => () => {},
    settings: vue.ref({ muted: false, byPerson: {} }),
    tones: vue.ref([]),
  }));
});
afterEach(() => {
  app?.unmount();
  document.body.replaceChildren();
  vi.unstubAllGlobals();
});

describe("calls in the Linux app", () => {
  const answers = ["answer", "answerVideo", "holdAndAnswer", "endAndAnswer", "joinConference"].map(
    (key) => translate(`calls.${key}`),
  );

  it.each([
    ["one person", ring],
    ["a conference", { ...ring, conference: true }],
  ])("says so to somebody rung by %s, who can still decline", (_, rung) => {
    const root = mount("CallIncoming", { rings: [rung] });
    expect(root.textContent).toContain("Amina");
    expect(root.textContent).toContain(WORDS);
    for (const answer of answers) expect(button(root, answer), answer).toBeUndefined();

    button(root, "Decline")!.click();
    expect(decline).toHaveBeenCalledWith(rung);
  });

  it("offers answering, and no such words, where calls work", () => {
    unsupported.value = null;
    const root = mount("CallIncoming", { rings: [ring] });
    expect(root.textContent).not.toContain(WORDS);
    expect(button(root, translate("calls.answer"))).toBeDefined();
    expect(button(root, translate("calls.answerVideo"))).toBeDefined();
  });

  it("says why when the crossed-out phone is pressed", async () => {
    const root = mount("CallUnavailable");
    expect(root.textContent).not.toContain(WORDS);
    button(root, translate("calls.unsupported.title"))!.click();
    await vue.nextTick();
    expect(root.textContent).toContain(WORDS);
  });
});
