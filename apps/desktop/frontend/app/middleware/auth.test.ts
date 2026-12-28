// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from "vitest";
import { ref } from "vue";

/* Where the application opens, on a baraza it remembers. */

const go = vi.hoisted(() => ({ current: "https://a.example", session: false }));
vi.mock("#bindings/api", () => ({
  Service: { CurrentServer: async () => go.current, HasSession: async () => go.session },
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
  async refresh() {
    ready.value = true;
    signedIn.value = true;
  },
  setupStatus: () => Promise.reject(new TypeError("unreachable")),
}));

const { default: auth } = await import("./auth");
const opens = () => (auth as (to: unknown) => Promise<unknown>)({ fullPath: "/rooms/1" });

beforeEach(() => {
  signedIn.value = ready.value = go.session = false;
  go.current = "https://a.example";
});

it("asks for an address where there is no baraza", async () => {
  go.current = "";
  expect(await opens()).toBe("servers");
});

it("asks somebody to sign in once it has started again, reachable or not", async () => {
  expect(await opens()).toBe("signin");
  expect(signedIn.value).toBe(false);
});

it("keeps somebody signed in where the window alone was loaded again", async () => {
  go.session = true;
  expect(await opens()).toBeUndefined();
});
