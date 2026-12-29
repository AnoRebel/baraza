import type { ServerInfo } from "@baraza/types";
import * as vue from "vue";
import { beforeEach, expect, it, vi } from "vitest";

/* What is known of a baraza is the one's being used, whichever was before it. */

const go = vi.hoisted(() => ({ servers: [] as string[], current: "" }));
vi.mock("#bindings/api", () => ({
  Service: {
    Servers: async () => go.servers,
    CurrentServer: async () => go.current,
    Reachable: async () => ({ baraza: true }),
    async UseServer(url: string) {
      if (!go.servers.includes(url)) go.servers.push(url);
      go.current = url;
    },
    async ForgetServer(url: string) {
      go.servers = go.servers.filter((each) => each !== url);
      if (go.current === url) go.current = go.servers[0] ?? "";
    },
  },
}));

for (const name of ["ref", "computed"] as const) vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useAuth", () => ({ leave: () => {} }));
vi.stubGlobal("useState", (_name: string, initial: () => unknown) => vue.ref(initial()));

/** The questions not yet answered, each with the baraza it went to. */
let asked: { server: string; answer: () => void; fail: () => void }[] = [];
vi.stubGlobal("useApi", () => ({
  get: () =>
    new Promise((resolve, reject) => {
      const server = go.current;
      const name = new URL(server).hostname;
      asked.push({
        server,
        answer: () =>
          resolve({
            canonicalAddress: name,
            branding: { name, initials: "B" },
            capabilities: [name === "a.example" ? "gif-search" : "translation"],
          } as unknown as ServerInfo),
        fail: () => reject(new Error("nothing answers")),
      });
    }),
}));

let about: typeof import("#layers/ui/app/composables/useServerInfo");
let servers: ReturnType<typeof import("./useServers").useServers>;
const settled = () => new Promise((resolve) => setTimeout(resolve));

beforeEach(async () => {
  vi.resetModules();
  asked = [];
  go.servers = ["https://a.example", "https://b.example"];
  go.current = "https://a.example";
  about = await import("#layers/ui/app/composables/useServerInfo");
  vi.stubGlobal("useServerInfo", about.useServerInfo);
  // As the page on screen does.
  about.useServerInfo();
  servers = (await import("./useServers")).useServers();
});

function shown() {
  const { info, branding, offers } = about.useServerInfo();
  return {
    address: info.value?.canonicalAddress,
    name: branding.value.name,
    features: (["gif-search", "translation"] as const).filter((each) => offers(each)),
  };
}
const A = { address: "a.example", name: "a.example", features: ["gif-search"] };
const B = { address: "b.example", name: "b.example", features: ["translation"] };
const NOTHING = { address: undefined, name: "Baraza", features: [] };

it.each([
  ["changing to it", () => servers.use("https://b.example")],
  ["adding it", () => servers.add("https://b.example")],
  ["removing the one before", () => servers.forget("https://a.example")],
])("is asked for again on %s", async (_how, change) => {
  asked[0]!.answer();
  await settled();
  expect(shown()).toEqual(A);

  await change();
  // Nothing of the one before while the new one has not answered.
  expect(shown()).toEqual(NOTHING);
  expect(asked.map((each) => each.server)).toEqual(["https://a.example", "https://b.example"]);

  asked[1]!.answer();
  await settled();
  expect(shown()).toEqual(B);
});

it("stays as it is when one that is not in use is removed", async () => {
  asked[0]!.answer();
  await settled();
  await servers.forget("https://b.example");
  expect(shown()).toEqual(A);
  expect(asked).toHaveLength(1);
});

it.each(["answer", "fail"] as const)(
  "does not keep an answer on its way from the one before (%s)",
  async (late) => {
    await servers.use("https://b.example");
    asked[0]![late]();
    await settled();
    expect(shown()).toEqual(NOTHING);
    // And the question to the new one still stands, rather than being asked twice.
    expect(asked).toHaveLength(2);

    asked[1]!.answer();
    await settled();
    expect(shown()).toEqual(B);
  },
);
