// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as vue from "vue";

import { compileComponent, settled, showComponent } from "../lib/testing/compile";

const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const Icon = (name: string) => () => vue.h("svg", { class: name });

const languagePreference = vue.ref("system");
const language = vue.ref("en");
const spoken = vue.ref("en");

const chooser = compileComponent(join(import.meta.dirname, "LanguageChooser.vue"), {
  "lucide-vue-next": { Check: Icon("check"), Monitor: Icon("monitor") },
  "#layers/ui/app/components/ui/button": { Button },
});

let close = () => {};
function show(settings: boolean) {
  const shown = showComponent(chooser, { settings });
  close = shown.close;
  return () =>
    [...shown.root.querySelectorAll("button")]
      .filter((button) => button.getAttribute("aria-pressed") === "true")
      .map((button) => button.textContent!.trim());
}

beforeEach(() => {
  vi.stubGlobal("computed", vue.computed);
  vi.stubGlobal("useInterfacePreferences", () => ({ languagePreference, language }));
  vi.stubGlobal("useI18n", () => ({
    $t: (key: string) => key,
    $ts: (key: string) => key,
    $getLocale: () => spoken.value,
    $getLocales: () => [
      { code: "en", displayName: "English" },
      { code: "sw", displayName: "Kiswahili" },
    ],
  }));
  languagePreference.value = "system";
  language.value = spoken.value = "en";
});

afterEach(() => {
  close();
  vi.unstubAllGlobals();
});

it("shows what is spoken, and the choice once it is", async () => {
  const pressed = show(true);
  expect(pressed()).toEqual(["settings.followMyDevice"]);

  // Chosen, and its words not here yet, or not to be had.
  languagePreference.value = language.value = "sw";
  await settled();
  expect(pressed()).toEqual(["English"]);

  spoken.value = "sw";
  await settled();
  expect(pressed()).toEqual(["Kiswahili"]);
});

it("marks the one that is spoken before anybody is signed in", async () => {
  const pressed = show(false);
  expect(pressed()).toEqual(["English"]);
  expect(document.querySelector("[aria-pressed=true] .check")).not.toBeNull();
  expect(document.querySelectorAll(".check")).toHaveLength(1);
});

it("says what it is for to a screen reader in the language of the rest", () => {
  for (const [file, words] of [
    ["avatar/Avatar.vue", "room.online"],
    ["spinner/Spinner.vue", "room.loading"],
  ] as const)
    expect(readFileSync(join(import.meta.dirname, "ui", file), "utf8")).toContain(
      `:aria-label="$ts('${words}')"`,
    );
});
