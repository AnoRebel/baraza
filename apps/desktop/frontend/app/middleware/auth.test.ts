// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from "vitest";
import { ref } from "vue";

/* Where the application opens, on a baraza it remembers. */

const unreachable = () => Promise.reject(new TypeError("unreachable"));
const go = vi.hoisted(() => ({
  current: "https://a.example",
  session: false,
  setup: (): Promise<{ setupRequired: boolean }> => unreachable(),
}));
vi.mock("#bindings/api", () => ({
  Service: {
    CurrentServer: async () => go.current,
    SessionHere: async () => ({ held: go.session, who: go.session ? "me@a.example" : "" }),
  },
}));

const signedIn = ref(false);
const ready = ref(false);
vi.stubGlobal("defineNuxtRouteMiddleware", (middleware: unknown) => middleware);
vi.stubGlobal("navigateTo", (to: { name: string }) => to.name);
vi.stubGlobal("useI18n", () => ({ $localeRoute: (to: unknown) => to }));
vi.stubGlobal("useAuth", () => ({
  signedIn,
  ready,
  // Out of reach, whoever was here last is taken to be here still.
  async refresh(who: string) {
    expect(who).toBe("me@a.example");
    ready.value = true;
    signedIn.value = true;
  },
  setupStatus: () => go.setup(),
}));

const { default: auth } = await import("./auth");
const opens = () => (auth as (to: unknown) => Promise<unknown>)({ fullPath: "/rooms/1" });

beforeEach(() => {
  signedIn.value = ready.value = go.session = false;
  go.current = "https://a.example";
  go.setup = unreachable;
});

it("asks for an address where there is no baraza", async () => {
  go.current = "";
  expect(await opens()).toBe("servers");
});

it("asks somebody to sign in where nothing was kept, reachable or not", async () => {
  expect(await opens()).toBe("signin");
  expect(signedIn.value).toBe(false);
});

it("keeps somebody signed in who has a session, from this run or the last", async () => {
  go.session = true;
  expect(await opens()).toBeUndefined();
});

it("does not keep somebody waiting for a baraza that does not answer", async () => {
  vi.useFakeTimers();
  go.setup = () => new Promise(() => {});
  let opened: unknown;
  void opens().then((page) => (opened = page));
  await vi.advanceTimersByTimeAsync(4900);
  expect(opened).toBeUndefined();
  await vi.advanceTimersByTimeAsync(200);
  vi.useRealTimers();
  expect(opened).toBe("signin");
});

it("sets up a baraza nobody has set up yet, if it is slow to say so", async () => {
  go.setup = () => new Promise((resolve) => setTimeout(resolve, 50, { setupRequired: true }));
  expect(await opens()).toBe("setup");
});
