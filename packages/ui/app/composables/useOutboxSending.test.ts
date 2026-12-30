// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { computed, nextTick, ref } from "vue";

import { useOutbox } from "./useOutbox";

/* What sends the messages that wait, whichever page is open. */

const user = ref<{ id: string; address: string } | null>(null);
const queue = ref([]);
const send = vi.fn();
const sendRemote = vi.fn();
vi.stubGlobal("computed", computed);
vi.stubGlobal("useState", () => queue);
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useOutbox", useOutbox);
vi.stubGlobal("useRooms", () => ({ send, sendRemote }));

const seconds = 1000;
const unreachable = new TypeError("Failed to fetch");
const outbox = useOutbox();
let sending: { send: () => Promise<void> };

const wait = (clientToken: string, more = {}) =>
  outbox.keep(
    { clientToken, roomId: "room", body: clientToken, attachmentIds: ["f"], ...more },
    unreachable,
  );
const connection = (on: boolean) => {
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(on);
  window.dispatchEvent(new Event(on ? "online" : "offline"));
};
const after = (time: number) => vi.advanceTimersByTimeAsync(time);

beforeAll(async () => {
  const { useOutboxSending } = await import("./useOutboxSending");
  sending = useOutboxSending();
});
beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  queue.value = [];
  user.value = { id: "amina", address: "@amina@hapa.example" };
  send.mockReset().mockRejectedValue(unreachable);
  sendRemote.mockReset().mockResolvedValue({});
  connection(true);
});
afterEach(async () => {
  user.value = null;
  await nextTick();
  vi.useRealTimers();
});

it("tries again by itself, less and less often, and at least every ten minutes", async () => {
  wait("t1");
  await nextTick();
  await after(29 * seconds);
  expect(send).toHaveBeenCalledTimes(0);
  for (const pause of [1, 60, 120, 240, 480, 600, 600]) {
    const before = send.mock.calls.length;
    await after(pause * seconds - 1);
    expect(send).toHaveBeenCalledTimes(before);
    await after(1);
    expect(send).toHaveBeenCalledTimes(before + 1);
  }
});

it("has nothing to do once nothing waits", async () => {
  expect(vi.getTimerCount()).toBe(0);
  wait("t1");
  await nextTick();
  expect(vi.getTimerCount()).toBe(1);
  send.mockResolvedValue({ id: "$one" });
  const heard: unknown[] = [];
  window.addEventListener("baraza:sent", (event) => heard.push((event as CustomEvent).detail));
  await after(30 * seconds);
  expect(send).toHaveBeenCalledWith("room", "t1", "t1", ["f"]);
  expect(heard).toEqual([{ roomId: "room", sent: { id: "$one" } }]);
  expect(vi.getTimerCount()).toBe(0);
  await after(3600 * seconds);
  expect(send).toHaveBeenCalledTimes(1);
});

it("begins with a short wait again once something has gone", async () => {
  wait("t1");
  wait("t2", { roomId: "other" });
  await nextTick();
  await after(90 * seconds);
  expect(send).toHaveBeenCalledTimes(2);
  // The next is due in two minutes, and one of the two goes then.
  send.mockImplementation(async (room: string) => {
    if (room === "room") throw { status: 500 };
    return {};
  });
  await after(120 * seconds);
  expect(send).toHaveBeenCalledTimes(4);
  await after(30 * seconds);
  expect(send).toHaveBeenCalledTimes(5);
});

it("waits for the connection, and tries at once when it is back", async () => {
  connection(false);
  wait("t1");
  await nextTick();
  await after(3600 * seconds);
  expect(send).toHaveBeenCalledTimes(0);
  connection(true);
  await after(0);
  expect(send).toHaveBeenCalledTimes(1);
  // The server is there again, which the browser cannot tell.
  window.dispatchEvent(new Event("baraza:connected"));
  await after(0);
  expect(send).toHaveBeenCalledTimes(2);
});

it("leaves what somebody else wrote for them", async () => {
  wait("t1", { author: "@juma@hapa.example" });
  await nextTick();
  await after(3600 * seconds);
  user.value = null;
  await sending.send();
  expect(send).toHaveBeenCalledTimes(0);
});

it("sends what is asked for while it is sending", async () => {
  wait("t1");
  let answer = () => {};
  send.mockImplementationOnce(() => new Promise<void>((resolve) => (answer = resolve)));
  send.mockResolvedValue({});
  const first = sending.send();
  await after(0);
  wait("t2", { remote: true });
  outbox.again("t2");
  const second = sending.send();
  answer();
  await Promise.all([first, second]);
  expect(send).toHaveBeenCalledTimes(1);
  expect(sendRemote).toHaveBeenCalledWith("room", "t2", ["f"]);
});
