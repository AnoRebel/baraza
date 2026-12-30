// @vitest-environment jsdom
import * as vue from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
  put: ask("put"),
  patch: ask("patch"),
  delete: ask("delete"),
}));

const stop = vi.fn();
let microphone: Promise<object>;
let camera: Promise<object>;
let screen: Promise<object>;
Object.defineProperty(navigator, "mediaDevices", {
  value: {
    getUserMedia: ({ audio }: { audio?: boolean }) => (audio ? microphone : camera),
    getDisplayMedia: () => screen,
  },
});
class Stream {
  constructor(private tracks: Array<{ kind: string }> = []) {}
  getTracks = () => [...this.tracks];
  getVideoTracks = () => this.tracks.filter((each) => each.kind === "video");
  addTrack = (track: { kind: string }) => void this.tracks.push(track);
  removeTrack = (track: { kind: string }) =>
    void (this.tracks = this.tracks.filter((each) => each !== track));
}
vi.stubGlobal("MediaStream", Stream);
/** A camera or a screen, allowed when it is said to be. */
function asking() {
  const track = { kind: "video", stop: vi.fn(), addEventListener: () => {} };
  let allow!: () => void;
  const given = new Promise<object>((resolve) => (allow = () => resolve(new Stream([track]))));
  return { track, given, allow: () => allow() };
}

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
  microphone = Promise.resolve(new Stream([{ kind: "audio", stop } as { kind: string }]));
  answers = {
    "get /api/calls/ice": { iceServers: [] },
    "post /api/rooms/r1/call": call("c1", "r1"),
    "patch /api/rooms/r1/call": call("c1", "r1"),
    "post /api/rooms/r2/call": call("c2", "r2"),
    "put /api/rooms/r1/call/stage": call("c1", "r1"),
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

/*
 * The question for a camera or a screen can still be there when the call is
 * not, and the answer must not leave it on with no call to turn it off in.
 */
describe("a camera or screen allowed after its call was left", () => {
  const leaving = [
    ["by hand", "leave"],
    ["on the way to somewhere else", "leaveAll"],
  ] as const;

  it.each(leaving)("is put down: camera, %s", async (_, how) => {
    const c = await calling();
    await c.join("r1", false);
    const asked = asking();
    camera = asked.given;
    const toggling = c.toggleCamera();
    await c[how]();
    asked.allow();
    await toggling;
    expect(asked.track.stop).toHaveBeenCalledOnce();
    expect([c.calls.value, c.camera.value, c.local.value]).toEqual([{}, false, null]);
  });

  it("is put down where the same call was joined again", async () => {
    const c = await calling();
    await c.join("r1", false);
    const asked = asking();
    camera = asked.given;
    const toggling = c.toggleCamera();
    await c.leave();
    await c.join("r1", false);
    asked.allow();
    await toggling;
    expect([asked.track.stop.mock.calls.length, c.camera.value]).toEqual([1, false]);
  });

  it.each(leaving)("is put down: the camera of a call being joined, %s", async (_, how) => {
    const c = await calling();
    // Joined with sound first, so that the camera is asked for by itself.
    await c.join("r2", false);
    const asked_ = asking();
    camera = asked_.given;
    const joining = c.join("r1", true, { ring: true });
    await vi.advanceTimersByTimeAsync(0);
    void c.leave("r2");
    const left = c[how]();
    await vi.advanceTimersByTimeAsync(4000);
    await left;
    asked_.allow();
    await joining;
    expect(asked_.track.stop).toHaveBeenCalledOnce();
    expect([c.calls.value, c.camera.value, c.joining.value]).toEqual([{}, false, false]);
    expect(asked.filter((each) => each.endsWith("/ring"))).toEqual([]);
  });

  it.each(leaving)("is put down: a screen, %s", async (_, how) => {
    const c = await calling();
    await c.join("r1", false);
    const { track, given, allow } = asking();
    screen = given;
    const sharing = c.shareScreen();
    await c[how]();
    allow();
    await sharing;
    expect(track.stop).toHaveBeenCalledOnce();
    expect([c.calls.value, c.screen.value]).toEqual([{}, null]);
    expect(asked).not.toContain("put /api/rooms/r1/call/stage");
  });

  it("is put down: a screen the server is still being asked about", async () => {
    const c = await calling();
    await c.join("r1", false);
    const { track, given, allow } = asking();
    screen = given;
    allow();
    let take!: (state: object) => void;
    answers["put /api/rooms/r1/call/stage"] = new Promise((resolve) => (take = resolve));
    const sharing = c.shareScreen();
    await vi.advanceTimersByTimeAsync(0);
    await c.leave();
    take(call("c1", "r1"));
    await sharing;
    expect(track.stop).toHaveBeenCalledOnce();
    expect([c.calls.value, c.screen.value]).toEqual([{}, null]);
  });
});

it("still turns the camera on in a call, and off as it is left", async () => {
  const c = await calling();
  await c.join("r1", false);
  const { track, given, allow } = asking();
  camera = given;
  allow();
  await c.toggleCamera();
  expect([c.camera.value, track.stop.mock.calls.length]).toEqual([true, 0]);
  const off = c.toggleCamera();
  const left = c.leave();
  await Promise.all([off, left]);
  // Anything here would be taken for a microphone by the next call.
  expect([c.camera.value, c.local.value]).toEqual([false, null]);
});
