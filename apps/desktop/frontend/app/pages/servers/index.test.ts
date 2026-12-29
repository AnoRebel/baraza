// @vitest-environment jsdom
import { join } from "node:path";

import * as vue from "vue";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";

/* Adding a baraza by its address, typed by hand. */

const go = vi.hoisted(() => ({
  servers: [] as string[],
  current: "",
  asked: [] as string[],
  answers: async (): Promise<{ baraza: boolean; leadsTo?: string }> => ({ baraza: true }),
}));
vi.mock("#bindings/api", () => ({
  Service: {
    Servers: async () => [...go.servers],
    CurrentServer: async () => go.current,
    CredentialStorage: async () => "keychain",
    async Reachable(address: string) {
      go.asked.push(address);
      return go.answers();
    },
    async UseServer(address: string) {
      const url = address.includes("://") ? address : `https://${address}`;
      if (!go.servers.includes(url)) go.servers.push(url);
      go.current = url;
    },
  },
}));

for (const name of ["ref", "watch", "nextTick", "onMounted"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useState", (_name: string, initial: () => unknown) => vue.ref(initial()));
vi.stubGlobal("useAuth", () => ({ leave: () => {} }));
vi.stubGlobal("useServerInfo", () => ({ askAgain: async () => {} }));
vi.stubGlobal("useHead", () => {});
vi.stubGlobal("useI18n", () => ({
  $t: (key: string) => key,
  $ts: (key: string, values?: object) => (values ? `${key} ${JSON.stringify(values)}` : key),
  $localeRoute: (to: { name: string }) => to.name,
}));
let leave = () => {};
vi.stubGlobal("onBeforeRouteLeave", (does: () => void) => (leave = does));
const navigateTo = vi.fn();
vi.stubGlobal("navigateTo", navigateTo);
let unfinished: string[] = [];
vi.stubGlobal("useUnfinished", () => ({ unfinished: () => unfinished }));

const { useServers } = await import("../../composables/useServers");
vi.stubGlobal("useServers", useServers);

const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const Input = vue.defineComponent({
  props: ["modelValue"],
  emits: ["update:modelValue"],
  setup:
    (props, { emit, attrs }) =>
    () =>
      vue.h("input", {
        ...attrs,
        value: props.modelValue,
        onInput: (e: Event) => emit("update:modelValue", (e.target as HTMLInputElement).value),
      }),
});
const Page = compileComponent(join(import.meta.dirname, "index.vue"), {
  "lucide-vue-next": { ScanQrCode: vue.defineComponent(() => () => null) },
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/input": { Input },
  "#bindings/api": await import("#bindings/api"),
});

let shown: ReturnType<typeof showComponent>;
const anyway = () =>
  [...document.querySelectorAll("button")].find((b) => b.textContent === "scan.addAnyway");
const said = () => document.querySelector('[role="alert"]')?.textContent?.trim();
async function type(address: string) {
  const field = document.querySelector("input")!;
  field.value = address;
  field.dispatchEvent(new Event("input"));
  await settled();
}
async function add(address: string) {
  await type(address);
  document.querySelector("form")!.dispatchEvent(new Event("submit"));
  await settled();
}

beforeEach(async () => {
  go.servers = [];
  go.current = "";
  go.asked = [];
  go.answers = async () => ({ baraza: true });
  unfinished = [];
  navigateTo.mockClear();
  shown = showComponent(Page, {}, { NuxtLink: Button });
  await settled();
});
afterEach(() => {
  shown.close();
  document.body.innerHTML = "";
});

it("adds one that says what it is, and goes on to sign in", async () => {
  await add("b.example");
  expect(go.servers).toEqual(["https://b.example"]);
  expect(navigateTo).toHaveBeenCalledExactlyOnceWith("signin");
});

it("asks before adding one that does not say so", async () => {
  go.answers = async () => ({ baraza: false });
  await add(" b.example/some/page ");
  expect(said()).toBe('scan.unsure {"host":"b.example"}');
  expect(go.servers).toEqual([]);
  expect(navigateTo).not.toHaveBeenCalled();
  expect(document.activeElement).not.toBe(anyway());

  anyway()!.click();
  await settled();
  expect(go.asked).toHaveLength(1);
  expect(go.servers).toHaveLength(1);
  expect(navigateTo).toHaveBeenCalledExactlyOnceWith("signin");
});

it("adds nothing for somebody who types another address instead", async () => {
  go.answers = async () => ({ baraza: false });
  await add("b.example");
  await type("c.example");
  expect(anyway()).toBeUndefined();
  expect(said()).toBeUndefined();
  expect(go.servers).toEqual([]);
});

it("offers the one it leads to instead, and adds that under its own address", async () => {
  go.answers = async () => ({ baraza: true, leadsTo: "https://www.b.example" });
  await add("b.example");
  expect(said()).toBe('scan.leadsTo {"host":"b.example","other":"www.b.example"}');
  expect(go.servers).toEqual([]);
  expect(anyway()).toBeUndefined();

  go.answers = async () => ({ baraza: true });
  const button = [...document.querySelectorAll("button")].find(
    (each) => each.textContent === 'scan.add {"host":"www.b.example"}',
  )!;
  expect(document.activeElement).not.toBe(button);
  button.click();
  await settled();
  expect(go.asked).toEqual(["b.example", "https://www.b.example"]);
  expect(go.servers).toEqual(["https://www.b.example"]);
  expect(navigateTo).toHaveBeenCalledExactlyOnceWith("signin");
});

it("offers the one it leads to where that one does not say what it is either", async () => {
  go.answers = async () => ({ baraza: false, leadsTo: "https://www.b.example" });
  await add("b.example");
  expect(said()).toBe(
    'scan.leadsTo {"host":"b.example","other":"www.b.example"} scan.unsure {"host":"www.b.example"}',
  );
  expect(go.servers).toEqual([]);
  anyway()!.click();
  await settled();
  expect(go.servers).toEqual(["https://www.b.example"]);
  expect(go.asked).toEqual(["b.example"]);
});

it("adds one after all when the page was nearly left", async () => {
  // Settings, with no baraza chosen, leads back here.
  leave();
  await add("b.example");
  expect(go.servers).toEqual(["https://b.example"]);
  expect(navigateTo).toHaveBeenCalledExactlyOnceWith("signin");
});

it("says only why where nothing answers", async () => {
  go.answers = async () => {
    throw new Error("nothing answered at https://b.example");
  };
  await add("b.example");
  expect(said()).toBe('scan.noAnswer {"host":"b.example"}');
  expect(anyway()).toBeUndefined();
  expect(go.servers).toEqual([]);
});

it("uses one already on the list without asking what it is", async () => {
  go.servers = ["https://B.example:443"];
  go.answers = async () => ({ baraza: false });
  await add("b.example");
  expect(go.asked).toEqual([]);
  expect(go.servers).toEqual(["https://B.example:443"]);
  expect(navigateTo).toHaveBeenCalled();
});

it.each(["they are leaving the page", "a call has begun"])("adds nothing once %s", async (what) => {
  let answer = (_found: { baraza: boolean }) => {};
  go.answers = () => new Promise((resolve) => (answer = resolve));
  await add("slow.example");
  if (what === "a call has begun") unfinished = ["inCall"];
  else leave();
  answer({ baraza: true });
  await settled();
  expect(go.servers).toEqual([]);
  expect(navigateTo).not.toHaveBeenCalled();
  if (unfinished.length) expect(said()).toMatch(/^scan\.busy/);
});

it("does not change it again when another was chosen meanwhile", async () => {
  go.servers = ["https://a.example", "https://c.example"];
  go.current = "https://a.example";
  let answer = (_found: { baraza: boolean }) => {};
  go.answers = () => new Promise((resolve) => (answer = resolve));
  await add("slow.example");
  go.current = "https://c.example";
  answer({ baraza: true });
  await settled();
  expect(go.servers).toEqual(["https://a.example", "https://c.example"]);
  expect(go.current).toBe("https://c.example");
  expect(navigateTo).not.toHaveBeenCalled();
});

it("leaves the keyboard at the address where the offer has gone", async () => {
  go.answers = async () => ({ baraza: false });
  await add("b.example");
  anyway()!.focus();
  unfinished = ["inCall"];
  anyway()!.click();
  await settled();
  expect(said()).toMatch(/^scan\.busy/);
  expect(document.activeElement).toBe(document.querySelector("#address"));
});

it.each([
  [
    "http://b.example",
    "insecure address: b.example would send your password and messages unencrypted, where",
    'scan.unencrypted {"host":"b.example"}',
  ],
  ["not an address", "insecure address: that is not an address this can read", "scan.unreadable"],
  ["ftp://b.example", "insecure address: a server address begins with https://", "scan.unreadable"],
])("says why %s is refused in the reader's language", async (typed, goSays, words) => {
  go.answers = async () => {
    throw new Error(goSays);
  };
  await add(typed);
  expect(said()).toContain(words);
  expect(anyway()).toBeUndefined();
});
