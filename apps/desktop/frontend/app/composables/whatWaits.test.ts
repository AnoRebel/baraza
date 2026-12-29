// @vitest-environment jsdom
import { createApiClient } from "@baraza/types";
import * as vue from "vue";
import { beforeEach, expect, it, vi } from "vitest";

import { createWailsTransport } from "~/lib/transport";
import { useAuth } from "#layers/ui/app/composables/useAuth";
import { useOutbox, useOutboxQueue } from "#layers/ui/app/composables/useOutbox";

/* What waits to be sent to one baraza, when another is chosen. */

const A = "https://a.example";
const B = "https://b.example";
const go = vi.hoisted(() => ({
  current: "",
  servers: [] as string[],
  /** Who has a session at each. */
  sessions: {} as Record<string, string>,
  /** The messages sent, and to where. */
  posted: [] as string[],
  /** What the next message is held up by on its way. */
  held: null as Promise<void> | null,
}));
vi.mock("#bindings/api", () => ({
  Service: {
    Servers: async () => go.servers,
    CurrentServer: async () => go.current,
    async UseServer(url: string) {
      go.current = url;
    },
    async ForgetServer(url: string) {
      go.servers = go.servers.filter((each) => each !== url);
      if (go.current === url) go.current = go.servers[0] ?? "";
    },
    // Less careful than the one there is, which sends nothing for one baraza to
    // another: that is not all this rests on.
    async Send({ method, path, body }: { method: string; path: string; body?: unknown }) {
      const who = go.sessions[go.current];
      if (path === "/api/me")
        return who ? { ok: true, body: { id: who, address: who } } : { ok: false, status: 401 };
      if (method !== "POST") return { ok: true, body: { permissions: [] } };
      go.posted.push(`${(body as { body: string }).body} to ${go.current}`);
      await go.held;
      return { ok: true, body: { id: "$one" } };
    },
  },
}));

const states = new Map<string, unknown>();
vi.stubGlobal("useState", (key: string, first: () => unknown) => {
  if (!states.has(key)) states.set(key, vue.ref(first()));
  return states.get(key);
});
for (const name of ["ref", "computed", "watch", "readonly"] as const)
  vi.stubGlobal(name, vue[name]);
const api = createApiClient(
  createWailsTransport(
    (await import("#bindings/api")).Service as never,
    () => "",
    () => useAuth().user.value?.address ?? "",
  ),
);
vi.stubGlobal("useApi", () => api);
vi.stubGlobal("useAuth", useAuth);
vi.stubGlobal("useOutbox", useOutbox);
vi.stubGlobal("useOutboxQueue", useOutboxQueue);
vi.stubGlobal("useServerInfo", () => ({ askAgain: async () => {} }));
vi.stubGlobal("useRooms", () => ({
  send: (room: string, body: string) => api.post(`/api/rooms/${room}/messages`, { body }),
}));
const { useServers } = await import("./useServers");
const { useOutboxSending } = await import("#layers/ui/app/composables/useOutboxSending");

const connected = async () => {
  window.dispatchEvent(new Event("baraza:connected"));
  await vi.waitFor(() => new Promise((resolve) => setTimeout(resolve)));
};
const waiting = () => useOutboxQueue().value.map(({ body }) => body);

beforeEach(async () => {
  localStorage.clear();
  go.current = A;
  go.servers = [A, B];
  go.sessions = { [A]: "asha@a.example" };
  go.posted = [];
  go.held = null;
  useOutboxQueue().value = [];
  await useAuth().refresh();
  for (const body of ["one", "two"])
    useOutbox().keep({ clientToken: body, roomId: "r", body, attachmentIds: [] });
  useOutboxSending();
});

it.each([
  ["another is used, with nobody there", () => useServers().use(B), ""],
  ["another is used, with somebody there", () => useServers().use(B), "asha@b.example"],
  ["it is removed", () => useServers().forget(A), ""],
])("goes on waiting when %s", async (_when, change, who) => {
  if (who) go.sessions[B] = who;
  const changed = change();
  // As soon as it has changed, before anything else is heard of it.
  await vi.waitUntil(() => go.current === B, { interval: 0 });
  await connected();
  await changed;
  if (who) await useAuth().refresh("nobody");
  await connected();
  expect(go.posted).toEqual([]);
  expect(waiting()).toEqual(["one", "two"]);
  if (!go.servers.includes(A)) return;

  await useServers().use(A);
  await useAuth().refresh();
  await connected();
  expect(go.posted).toEqual([`one to ${A}`, `two to ${A}`]);
  expect(waiting()).toEqual([]);
});

it("stops where it was when another is used in the middle of sending", async () => {
  let arrive = () => {};
  go.held = new Promise((resolve) => (arrive = resolve));
  await connected();
  await useServers().use(B);
  arrive();
  await connected();
  expect(go.posted).toEqual([`one to ${A}`]);
  expect(waiting()).toEqual(["two"]);
});

it("stays with whoever is here when one that is not in use is removed", async () => {
  await useServers().forget(B);
  expect(useAuth().user.value?.address).toBe("asha@a.example");
});
