import { beforeEach, expect, it, vi } from "vitest";

import { shareLive, type Bridge } from "./live";

/* One connection in Go, for all the parts of the interface that listen to one. */

let bridge: { [does in keyof Bridge]: ReturnType<typeof vi.fn> };
let live: ReturnType<typeof shareLive>;
let who: string;
const settled = () => new Promise((resolve) => setTimeout(resolve));

beforeEach(() => {
  who = "asha@a.example";
  bridge = {
    connect: vi.fn(async () => live.opened()),
    send: vi.fn(async () => {}),
    close: vi.fn(async () => {}),
  };
  live = shareLive(bridge as unknown as Bridge, () => who);
});

function owner() {
  const heard: string[] = [];
  const socket = live.openSocket({
    onOpen: () => heard.push("open"),
    onMessage: (data) => heard.push(data),
    onClose: () => {
      heard.push("close");
      socket.close();
    },
  });
  return { heard, ...socket };
}
const said = () => bridge.send.mock.calls.map(([message]) => message);

it("is opened once and closed once, however many listen", async () => {
  const layout = owner();
  const room = owner();
  await settled();
  // One that comes later hears that it is open.
  const late = owner();
  await settled();
  live.frame("a message");
  for (const { heard } of [layout, room, late]) expect(heard).toEqual(["open", "a message"]);
  expect(bridge.connect).toHaveBeenCalledTimes(1);

  // The layout still listens once the conversation is left.
  room.close();
  room.close();
  late.close();
  expect(bridge.close).not.toHaveBeenCalled();
  live.frame("another");
  expect(layout.heard).toEqual(["open", "a message", "another"]);
  expect(room.heard).toHaveLength(2);
  layout.close();
  expect(bridge.close).toHaveBeenCalledTimes(1);
});

it("goes on with what a conversation listened to, and says it is off the screen", async () => {
  const layout = owner();
  const room = owner();
  await settled();
  room.send({ action: "subscribe", rooms: ["r1"], since: { r1: 4 } });
  room.send({ action: "viewing", room: "r1" });
  room.close();
  expect(said().at(-1)).toEqual({ action: "viewing", room: "" });
  expect(said()).not.toContainEqual(expect.objectContaining({ action: "unsubscribe" }));

  // And after the connection was lost.
  bridge.send.mockClear();
  live.closed();
  expect(layout.heard.at(-1)).toBe("close");
  owner();
  await settled();
  expect(said()).toEqual([{ action: "subscribe", rooms: ["r1"] }]);

  // Not for whoever comes next, at this baraza or another.
  bridge.send.mockClear();
  live.closed();
  who = "juma@b.example";
  owner();
  await settled();
  expect(said()).toEqual([]);
});

it("leaves the conversation that was opened in place of another on the screen", async () => {
  const before = owner();
  const after = owner();
  await settled();
  before.send({ action: "viewing", room: "r1" });
  after.send({ action: "viewing", room: "r2" });
  before.close();
  expect(said().at(-1)).toEqual({ action: "viewing", room: "r2" });
});

it("stops listening to a conversation once nobody asks for it", async () => {
  const one = owner();
  const other = owner();
  await settled();
  for (const each of [one, other]) each.send({ action: "subscribe", rooms: ["r1"] });
  bridge.send.mockClear();
  one.send({ action: "unsubscribe", rooms: ["r1"] });
  expect(said()).toEqual([]);
  other.send({ action: "unsubscribe", rooms: ["r1"] });
  expect(said()).toEqual([{ action: "unsubscribe", rooms: ["r1"] }]);
});

it("leaves none open behind somebody who went while it was being opened", async () => {
  let answer = () => {};
  bridge.connect.mockImplementationOnce(() => new Promise<void>((resolve) => (answer = resolve)));
  const gone = owner();
  await settled();
  gone.close();
  answer();
  await settled();
  expect(bridge.close).toHaveBeenCalledTimes(2);
  expect(gone.heard).toEqual([]);
});

it("does not close the next one by closing the last", async () => {
  let closed = () => {};
  const first = owner();
  await settled();
  bridge.close.mockImplementationOnce(() => new Promise<void>((resolve) => (closed = resolve)));
  first.close();
  const next = owner();
  await settled();
  expect(bridge.connect).toHaveBeenCalledTimes(1);
  closed();
  await settled();
  expect(bridge.connect).toHaveBeenCalledTimes(2);
  expect(next.heard).toEqual(["open"]);
});

it("says that it closed where it could not be opened, once for each", async () => {
  bridge.connect.mockRejectedValueOnce(new Error("refused"));
  const both = [owner(), owner()];
  await settled();
  for (const { heard } of both) expect(heard).toEqual(["close"]);
  // A failure that comes late says nothing about the one there is now.
  let fail = () => {};
  bridge.connect.mockImplementationOnce(() => new Promise((_, reject) => (fail = () => reject())));
  const slow = owner();
  await settled();
  slow.close();
  const now = owner();
  await settled();
  fail();
  await settled();
  expect(now.heard).toEqual(["open"]);
});
