// @vitest-environment jsdom
import { join } from "node:path";

import * as vueuse from "@vueuse/core";
import * as lucide from "lucide-vue-next";
import * as reka from "reka-ui";
import { encode } from "uqr";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import { compileComponent, settled, showComponent } from "../lib/testing/compile";

/* The dialog that shows a code, mounted: what it offers, and what it says. */

const URL = "https://chat.example.org/u/neema";
const translate = (key: string, values: Record<string, string> = {}) =>
  String(
    key
      .split(".")
      .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en) ??
      key,
  ).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!);

for (const name of ["computed", "ref", "useId", "useTemplateRef"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $t: translate, $ts: translate }));
const save = vi.fn(async () => true);
vi.stubGlobal("useSaveFile", () => save);

const codePicture = vi.fn(async () => new Blob(["png"]));
const Button = vue.defineComponent({
  props: { label: String },
  setup:
    (props, { slots }) =>
    () =>
      vue.h("button", { "aria-label": props.label }, slots.default?.()),
});
const ShareCode = compileComponent(join(import.meta.dirname, "ShareCode.vue"), {
  "@vueuse/core": vueuse,
  "lucide-vue-next": lucide,
  "reka-ui": reka,
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/qr": {
    QrCode: compileComponent(join(import.meta.dirname, "ui/qr/QrCode.vue"), { uqr: { encode } }),
  },
  "#layers/ui/app/lib/share": { codePicture },
});

let shown: ReturnType<typeof showComponent>;
let closed: ReturnType<typeof vi.fn>;
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const button = (name: string) =>
  [...dialog()!.querySelectorAll("button")].find((each) => each.textContent!.trim() === name);

beforeEach(async () => {
  closed = vi.fn();
  shown = showComponent(ShareCode, {
    open: true,
    title: "Neema Mushi",
    hint: "A hint",
    url: URL,
    fileName: "neema.png",
    "onUpdate:open": closed,
  });
  await settled();
});
afterEach(() => {
  shown.close();
  document.body.innerHTML = "";
  for (const name of ["clipboard", "share"]) Reflect.deleteProperty(navigator, name);
  vi.clearAllMocks();
});
const offer = (name: string, value: unknown) =>
  Object.defineProperty(navigator, name, { configurable: true, value });

describe("the dialog with a code", () => {
  it("has the name, the hint, the code and its link", () => {
    expect(document.getElementById(dialog()!.getAttribute("aria-labelledby")!)!.textContent).toBe(
      "Neema Mushi",
    );
    expect(dialog()!.textContent).toContain("A hint");
    expect(dialog()!.textContent).toContain(URL);
    expect(dialog()!.querySelector('svg[role="img"]')!.getAttribute("aria-label")).toBe(
      "Code for Neema Mushi",
    );
  });

  it("copies the link, and says when it could not", async () => {
    const status = () => dialog()!.querySelector('[role="status"]')!.textContent!.trim();
    button("Copy link")!.click();
    await settled();
    expect(status()).toBe(en.code.couldNotCopy);

    const writeText = vi.fn(async () => {});
    offer("clipboard", { writeText });
    button("Copy link")!.click();
    await settled();
    expect(writeText).toHaveBeenCalledWith(URL);
    expect(status()).toBe(en.code.copied);
  });

  it("saves the picture under the name it was given", async () => {
    button("Save picture")!.click();
    await settled();
    expect(codePicture).toHaveBeenCalledWith(expect.anything(), "Neema Mushi");
    expect(save).toHaveBeenCalledWith(expect.any(Blob), "neema.png");
  });

  it("offers Share only where the device has it", async () => {
    expect(button("Share")).toBeUndefined();
    shown.close();
    const share = vi.fn(async () => {
      throw new DOMException("changed their mind", "AbortError");
    });
    offer("share", share);
    shown = showComponent(ShareCode, { open: true, title: "Neema", url: URL, fileName: "n.png" });
    await settled();
    button("Share")!.click();
    await settled();
    expect(share).toHaveBeenCalledWith({ title: "Neema", url: URL });
    expect(dialog()!.querySelector('[role="status"]')!.textContent!.trim()).toBe("");
  });

  it("closes on Escape", () => {
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(closed).toHaveBeenCalledWith(false);
  });
});
