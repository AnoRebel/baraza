// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { flushPromises, mount } from "@vue/test-utils";
import ts from "typescript";
import * as vue from "vue";
import { compileScript, parse } from "vue/compiler-sfc";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

/*
 * What closing the window does, from the question to what is kept of the answer.
 *
 * The question is the one app.vue asks and the setting is the one the settings
 * show, taken from their templates and mounted with the real dialog: which
 * press means what is decided there, and that is what went wrong once.
 */

const { subscriptions, emitted } = vi.hoisted(() => ({
  subscriptions: new Map<string, () => void>(),
  emitted: [] as unknown[],
}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On(name: string, handler: () => void) {
      subscriptions.set(name, handler);
      return () => {};
    },
    Emit: (_name: string, data: unknown) => emitted.push(data),
  },
}));

const states = new Map<string, vue.Ref>();
const say = (key: string) => key;
for (const name of ["ref", "nextTick", "onMounted", "onBeforeUnmount", "onUnmounted", "useId"]) {
  vi.stubGlobal(name, vue[name as keyof typeof vue]);
}
vi.stubGlobal("useI18n", () => ({ $t: say, $ts: say }));
vi.stubGlobal("useState", (name: string, initial: () => unknown) => {
  if (!states.has(name)) states.set(name, vue.ref(initial()));
  return states.get(name);
});
vi.stubGlobal("onKeyStroke", (key: string, handler: () => void) => {
  const listen = (event: KeyboardEvent) => event.key === key && handler();
  window.addEventListener("keydown", listen);
  vue.onUnmounted(() => window.removeEventListener("keydown", listen));
});

const { useCloseBehaviour } = await import("./useCloseBehaviour");
const { menuEvents } = await import("~/lib/menu-events");
vi.stubGlobal("useCloseBehaviour", useCloseBehaviour);

const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const Checkbox = vue.defineComponent({
  props: { modelValue: Boolean },
  emits: ["update:modelValue"],
  setup:
    (props, { emit }) =>
    () =>
      vue.h("input", {
        type: "checkbox",
        checked: props.modelValue,
        onChange: () => emit("update:modelValue", !props.modelValue),
      }),
});

/** Compiles a component, with its imports pointed at real modules or stand-ins. */
function compile(source: string): vue.Component {
  const { descriptor } = parse(source);
  const script = compileScript(descriptor, { id: "closing", inlineTemplate: true });
  const js = ts.transpileModule(script.content, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
  }).outputText;
  const modules: Record<string, unknown> = {
    vue,
    "lucide-vue-next": { AlertTriangle: () => null },
    "#layers/ui/app/components/ui/button": { Button },
  };
  const body = js
    .replace(
      /import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["'];?/g,
      (_, names: string, from: string) =>
        `const {${names.replace(/\s+as\s+/g, ": ")}} = __modules[${JSON.stringify(from)}];`,
    )
    .replace(/export default/, "return");
  return new Function("__modules", body)(modules) as vue.Component;
}

const root = join(import.meta.dirname, "..");
const shared = join(root, "../../../../packages/ui/app/components");
const read = (path: string) => readFileSync(path, "utf8");
const only = (source: string, part: RegExp) => {
  const [found] = source.match(part) ?? [];
  if (!found) throw new Error(`nothing matches ${part}`);
  return found;
};

const app = read(join(root, "app.vue"));
const question = compile(
  `<script setup lang="ts">
  const { $t, $ts } = useI18n();
  ${only(app, /const \{[^}]*\} = useCloseBehaviour\(\);/)}
  </script>
  <template>${only(app, /<ConfirmDialog\s+v-if="askingCloseBehaviour"[^]*?\/>/)}</template>`,
);
const setting = compile(
  `<script setup lang="ts">
  const { $t } = useI18n();
  const closing = useCloseBehaviour();
  </script>
  <template>${only(
    read(join(root, "pages/appearance.vue")),
    /<label(?:(?!<label)[^])*?closing\.chosen[^]*?<\/label>/,
  )}</template>`,
);
const components = { ConfirmDialog: compile(read(join(shared, "ConfirmDialog.vue"))), Checkbox };

let mounted: ReturnType<typeof mount>[] = [];
const show = (component: vue.Component) => {
  const wrapper = mount(component, { attachTo: document.body, global: { components } });
  mounted.push(wrapper);
  return wrapper;
};

/** Closes the window for the first time, and waits for the question. */
async function close() {
  subscriptions.get(menuEvents.askCloseBehaviour)!();
  await flushPromises();
  return document.querySelector<HTMLElement>('[role="dialog"]')!;
}
const button = (label: string) =>
  [...document.querySelectorAll("button")].find((found) => found.textContent?.trim() === label)!;

beforeEach(() => {
  states.clear();
  emitted.length = 0;
  localStorage.clear();
});
afterEach(() => {
  for (const wrapper of mounted) wrapper.unmount();
  mounted = [];
});

describe("what closing the window does", () => {
  it("does not go by what 0.2.0 saved", async () => {
    localStorage.setItem("baraza-close-behaviour", "quit");
    show(question);
    await flushPromises();

    expect(emitted).toEqual([]);
    expect(states.get("close-behaviour")!.value).toBeNull();
    expect(localStorage.length, "what it saved should have gone").toBe(0);
  });

  it.each([
    [
      "Escape",
      () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })),
    ],
    ["a click beside it", () => document.querySelector<HTMLElement>('[role="dialog"]')!.click()],
  ])("takes %s for no answer, and asks again", async (_, dismiss) => {
    show(question);
    await close();
    dismiss();
    await flushPromises();

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(emitted).toEqual([]);
    expect(localStorage.length).toBe(0);
    expect(await close(), "it should ask at the next close").not.toBeNull();
  });

  it.each([
    ["desktop.keepRunning", "tray"],
    ["desktop.quitOnClose", "quit"],
  ])("keeps what %s says, for the next launch too", async (label, behaviour) => {
    show(question);
    await close();
    button(label).click();
    await flushPromises();

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(emitted).toEqual([{ behaviour }]);

    states.clear();
    emitted.length = 0;
    show(question);
    await flushPromises();
    expect(emitted, "the next launch was not told").toEqual([{ behaviour }]);
  });

  it("starts on staying, which is what a plain Enter then chooses", async () => {
    show(question);
    await close();
    expect(document.activeElement?.textContent?.trim()).toBe("desktop.keepRunning");
  });

  it("says in the settings that it will ask, until there is an answer", async () => {
    const shown = show(setting);
    await flushPromises();
    expect(shown.text()).toContain("desktop.appearance.stayInTrayUnanswered");

    await shown.find("input").trigger("change");
    expect(shown.text()).toContain("desktop.appearance.stayInTrayHint");
    expect(shown.text()).not.toContain("desktop.appearance.stayInTrayUnanswered");
  });
});

describe("a question with nothing to say about being put away", () => {
  it("takes Escape and a click beside it for cancel, as before", async () => {
    const cancel = vi.fn();
    mounted.push(
      mount(components.ConfirmDialog, {
        props: { title: "Delete?", onCancel: cancel },
        attachTo: document.body,
      }),
    );
    await flushPromises();
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    document.querySelector<HTMLElement>('[role="dialog"]')!.click();
    expect(cancel).toHaveBeenCalledTimes(2);
  });
});
