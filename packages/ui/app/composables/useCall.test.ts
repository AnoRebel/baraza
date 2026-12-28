// @vitest-environment jsdom
import * as vue from "vue";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

/* Leaving calls on the way to somewhere else, which must not take for ever. */

for (const name of ["ref", "computed", "shallowRef", "shallowReactive", "watch"] as const) {
  vi.stubGlobal(name, vue[name]);
}
vi.stubGlobal("inject", () => null);
vi.stubGlobal("useState", (_: string, init: () => unknown) => vue.ref(init()));
vi.stubGlobal("useRooms", () => ({}));
vi.stubGlobal("useConnection", () => ({ metered: vue.ref(false) }));
vi.stubGlobal("useAuth", () => ({ user: vue.ref({ id: "me" }) }));

const asked: string[] = [];
let answers: Record<string, unknown>;
const ask = (method: string) => async (path: string) => {
  asked.push(`${method} ${path}`);
  return answers[`${method} ${path}`];
};
vi.stubGlobal("useApi", () => ({
  get: ask("get"),
  post: ask("post"),
  patch: ask("patch"),
  delete: ask("delete"),
}));

const stop = vi.fn();
let microphone: Promise<object>;
Object.defineProperty(navigator, "mediaDevices", {
  value: { getUserMedia: () => microphone },
});

const never = new Promise<never>(() => {});
const call = (id: string, roomId: string) => ({ id, roomId, participants: [{ userId: "me" }] });

async function calling() {
  vi.resetModules();
  return (await import("./useCall")).useCall();
}

beforeEach(() => {
  vi.useFakeTimers();
  asked.length = 0;
  stop.mockClear();
  microphone = Promise.resolve({ getTracks: () => [{ kind: "audio", stop }] });
  answers = {
    "get /api/calls/ice": { iceServers: [] },
    "post /api/rooms/r1/call": call("c1", "r1"),
    "patch /api/rooms/r1/call": call("c1", "r1"),
    "post /api/rooms/r2/call": call("c2", "r2"),
  };
});
afterEach(() => vi.useRealTimers());

it("leaves every call, and goes on where the server does not answer", async () => {
  const c = await calling();
  await c.join("r1", false);
  await c.join("r2", false);
  answers["delete /api/rooms/r1/call"] = answers["delete /api/rooms/r2/call"] = never;

  let done = false;
  void c.leaveAll().then(() => (done = true));
  await vi.advanceTimersByTimeAsync(0);
  expect(asked.filter((each) => each.startsWith("delete"))).toHaveLength(2);
  expect([c.calls.value, stop.mock.calls.length]).toEqual([{}, 1]);
  await vi.advanceTimersByTimeAsync(4000);
  expect(done).toBe(true);
});

it("gives up on a call still waiting for the microphone", async () => {
  const c = await calling();
  let allow!: (media: object) => void;
  microphone = new Promise((resolve) => (allow = resolve));
  void c.join("r1", false);
  const left = c.leaveAll();
  await vi.advanceTimersByTimeAsync(4000);
  await left;
  allow({ getTracks: () => [{ kind: "audio", stop }] });
  await vi.advanceTimersByTimeAsync(0);
  expect([asked, c.calls.value, c.joining.value]).toEqual([[], {}, false]);
  expect(stop).toHaveBeenCalledOnce();
});

it("takes back joining one the server is still being asked about", async () => {
  const c = await calling();
  let start!: (started: object) => void;
  answers["post /api/rooms/r1/call"] = new Promise((resolve) => (start = resolve));
  void c.join("r1", false);
  await vi.advanceTimersByTimeAsync(0);
  const left = c.leaveAll();
  start(call("c1", "r1"));
  await left;
  expect(asked.at(-1)).toBe("delete /api/calls/c1");
  expect([c.calls.value, stop.mock.calls.length]).toEqual([{}, 1]);

  // The next one is not affected.
  answers["post /api/rooms/r1/call"] = call("c3", "r1");
  await c.join("r1", false);
  expect(Object.keys(c.calls.value)).toEqual(["r1"]);
});
