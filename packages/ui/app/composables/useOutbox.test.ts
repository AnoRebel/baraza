// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, ref } from "vue";

import { moveOutbox, outboxKey, useOutbox } from "./useOutbox";

const user = ref<{ address: string } | null>({ address: "@amina@hapa.example" });
vi.stubGlobal("computed", computed);
vi.stubGlobal("useState", (_: string, init: () => unknown) => ref(init()));
vi.stubGlobal("useAuth", () => ({ user }));

const unreachable = new TypeError("Failed to fetch");
const written = (clientToken: string, more = {}) => ({
  clientToken,
  roomId: "room",
  body: clientToken,
  attachmentIds: [],
  ...more,
});

const stored = () => JSON.parse(localStorage.getItem(outboxKey)!);

/** One lock at a time for each name, as a browser keeps between its windows. */
function locks() {
  let last: Promise<unknown> = Promise.resolve();
  vi.stubGlobal("navigator", {
    locks: { request: (_: string, work: () => unknown) => (last = last.then(work)) },
  });
}

beforeEach(() => {
  vi.stubGlobal("navigator", {});
  localStorage.clear();
  user.value = { address: "@amina@hapa.example" };
});

// It may only be known not to have gone once somebody else is signed in.
it("holds a message for whoever wrote it", () => {
  const outbox = useOutbox();
  const author = user.value!.address;
  user.value = { address: "@juma@pale.example" };
  outbox.keep(written("t1", { author }), unreachable);
  expect(outbox.waitingIn("room")).toEqual([]);
  user.value = { address: author };
  expect(outbox.waitingIn("room")).toHaveLength(1);
});

it("sends what waits, past what was refused, and each once", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), { status: 403 });
  outbox.keep(written("t2"), unreachable);
  outbox.keep(written("t3"), unreachable);
  const sent: string[] = [];
  await outbox.flush(async ({ clientToken }) => {
    sent.push(clientToken);
    if (clientToken === "t2") throw { status: 422 };
  });
  await outbox.flush(async ({ clientToken }) => void sent.push(clientToken));
  expect(sent).toEqual(["t2", "t3"]);
  expect(outbox.waitingIn("room").map(({ state }) => state)).toEqual(["refused", "refused"]);
});

it("keeps trying one the server could not take, whenever it is asked to", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), unreachable);
  outbox.keep(written("t2"), unreachable);
  const send = vi.fn(async () => Promise.reject({ status: 503 }));
  for (let tries = 0; tries < 9; tries += 1) await outbox.flush(send);
  // The second waits its turn.
  expect(send).toHaveBeenCalledTimes(9);
  expect(outbox.waitingIn("room").map(({ state }) => state)).toEqual([undefined, undefined]);
  expect(outbox.waits.value).toBe(true);
});

it("goes on with the other conversations past one the server cannot take", async () => {
  const outbox = useOutbox();
  outbox.keep(written("a1", { roomId: "a" }), unreachable);
  outbox.keep(written("b1", { roomId: "b" }), unreachable);
  outbox.keep(written("a2", { roomId: "a" }), unreachable);
  outbox.keep(written("c1", { roomId: "c" }), unreachable);
  const tried: string[] = [];
  const went = await outbox.flush(async ({ clientToken, roomId }) => {
    tried.push(clientToken);
    if (roomId === "a") throw { status: 500 };
  });
  expect(tried).toEqual(["a1", "b1", "c1"]);
  expect(went).toBe(true);
  expect(outbox.waitingIn("a").map(({ clientToken }) => clientToken)).toEqual(["a1", "a2"]);

  // With nobody there, asking about each would be asking for nothing.
  outbox.keep(written("b2", { roomId: "b" }), unreachable);
  const asked = vi.fn(async () => Promise.reject(unreachable));
  expect(await outbox.flush(asked)).toBe(false);
  expect(asked).toHaveBeenCalledTimes(1);
});

it("puts one behind those that wait, and sends it after them", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), unreachable);
  outbox.keep(written("t2", { remote: true }));
  expect(outbox.waitingIn("room").map(({ state }) => state)).toEqual([undefined, undefined]);
  const sent: string[] = [];
  await outbox.flush(async ({ clientToken }) => void sent.push(clientToken));
  expect(sent).toEqual(["t1", "t2"]);
  expect(outbox.waits.value).toBe(false);
});

// The queue of an older version, for a conversation it did not know was hosted
// elsewhere: refused here, and sent there once somebody says so.
it("sends an old message the right way when it is tried again", async () => {
  localStorage.setItem(outboxKey, JSON.stringify([{ ...written("old"), composedAt: 1 }]));
  const outbox = useOutbox();
  outbox.restore();
  const ways: unknown[] = [];
  const send = async ({ remote }: { remote?: boolean }) => {
    ways.push(remote);
    if (!remote) throw { status: 409 };
  };
  await outbox.flush(send);
  expect(outbox.waitingIn("room")).toMatchObject([{ state: "refused", status: 409 }]);
  outbox.again("old", true);
  await outbox.flush(send);
  expect(ways).toEqual([undefined, true]);
  expect(outbox.waitingIn("room")).toEqual([]);
});

it("follows its writer to a new username", async () => {
  const outbox = useOutbox();
  const was = user.value!.address;
  outbox.keep(written("t1"), unreachable);
  outbox.keep(written("t2", { author: "@juma@pale.example" }), unreachable);
  moveOutbox(outbox.queue, was, "@amina.k@hapa.example");
  user.value = { address: "@amina.k@hapa.example" };
  expect(outbox.waitingIn("room").map(({ clientToken }) => clientToken)).toEqual(["t1"]);

  // Moved before anything had been read from where it is kept.
  moveOutbox(ref([]), "@amina.k@hapa.example", "@amina.m@hapa.example");
  const next = useOutbox();
  next.restore();
  user.value = { address: "@amina.m@hapa.example" };
  expect(next.waitingIn("room").map(({ clientToken }) => clientToken)).toEqual(["t1"]);
});

/*
 * Two windows have one queue. What is sent, refused or deleted in one is not
 * sent by the other, and what one has on its way is not the other's to judge.
 */
describe("in two windows", () => {
  it("sends each message from one of them", async () => {
    locks();
    const [here, there] = [useOutbox(), useOutbox()];
    here.keep(written("t1", { remote: true }));
    here.keep(written("t2"));
    there.refresh();
    const sent: string[] = [];
    const send = async ({ clientToken }: { clientToken: string }) => {
      sent.push(clientToken);
      await new Promise((resolve) => setTimeout(resolve, 5));
    };
    await Promise.all([here.flush(send), there.flush(send)]);
    expect(sent).toEqual(["t1", "t2"]);
    expect(stored()).toEqual([]);
    expect(there.waitingIn("room")).toEqual([]);
  });

  it("does not take what the other has on its way for lost", async () => {
    locks();
    const [here, there] = [useOutbox(), useOutbox()];
    here.keep(written("t1", { remote: true }));
    let arrive = () => {};
    const sending = here.flush(() => new Promise<void>((resolve) => (arrive = resolve)));
    await vi.waitFor(() => expect(stored()[0].state).toBe("sending"));
    // Opened now, or told that the queue has changed.
    there.restore();
    there.refresh();
    expect(there.waitingIn("room").map(({ state }) => state)).toEqual(["sending"]);
    arrive();
    await sending;
    expect(stored()).toEqual([]);
  });

  it("knows what a window that was closed had on its way", async () => {
    locks();
    localStorage.setItem(
      outboxKey,
      JSON.stringify([{ ...written("t1", { remote: true }), composedAt: 1, state: "sending" }]),
    );
    const outbox = useOutbox();
    outbox.restore();
    await vi.waitFor(() =>
      expect(outbox.waitingIn("room").map(({ state }) => state)).toEqual(["unsure"]),
    );
  });

  it("loses nothing that the other has added meanwhile", () => {
    const [here, there] = [useOutbox(), useOutbox()];
    here.keep(written("t1"), unreachable);
    there.keep(written("t2"), unreachable);
    here.unsend("t1");
    expect(stored().map(({ clientToken }: { clientToken: string }) => clientToken)).toEqual(["t2"]);
  });
});

it("keeps what the browser has no room for, while the window is open", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), unreachable);
  const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("full");
  });
  outbox.keep(written("t2"), unreachable);
  outbox.refresh();
  expect(outbox.waitingIn("room")).toHaveLength(2);
  full.mockRestore();
  outbox.unsend("t1");
  expect(stored()).toHaveLength(1);
});

it("keeps what was refused when the application closes, and what a version before left", () => {
  useOutbox().keep(written("t1"), { status: 403 });
  const again = useOutbox();
  again.restore();
  expect(again.waitingIn("room")).toMatchObject([{ body: "t1", state: "refused" }]);

  localStorage.setItem(
    "baraza.outbox",
    JSON.stringify([{ ...written("old"), composedAt: 1, attempts: 3 }]),
  );
  again.restore();
  expect(again.waitingIn("room")).toMatchObject([{ body: "old" }]);
});

/*
 * Another baraza has nothing to know a second try by, so nothing that may have
 * reached it is sent again unless somebody says so.
 */
it("never sends twice by itself where another baraza hosts the conversation", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1", { remote: true }), unreachable);
  outbox.keep(written("t2", { remote: true }), { status: 401 });
  const sent: string[] = [];
  let answer = () => {};
  const first = outbox.flush(async ({ clientToken }) => {
    sent.push(clientToken);
    await new Promise<void>((_, reject) => (answer = () => reject(unreachable)));
  });
  await vi.waitFor(() => expect(sent).toEqual(["t2"]));

  // Closed meanwhile, or asked again: it may have gone.
  const reopened = useOutbox();
  reopened.restore();
  expect(reopened.waitingIn("room").map(({ state }) => state)).toEqual(["unsure", "unsure"]);
  const second = outbox.flush(async ({ clientToken }) => void sent.push(clientToken));
  answer();
  await Promise.all([first, second]);
  expect(sent).toEqual(["t2"]);
  expect(outbox.waitingIn("room").map(({ state }) => state)).toEqual(["unsure", "unsure"]);

  outbox.again("t1", true);
  await outbox.flush(async ({ clientToken }) => void sent.push(clientToken));
  expect(sent).toEqual(["t2", "t1"]);
});

it("sends nothing as whoever has signed in meanwhile", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), unreachable);
  outbox.keep(written("t2"), unreachable);
  const sent: string[] = [];
  await outbox.flush(async ({ clientToken }) => {
    sent.push(clientToken);
    user.value = { address: "@juma@pale.example" };
  });
  expect(sent).toEqual(["t1"]);
});

/* Taking back one that is being sent would leave it in two places. */
it("says whether one being sent went, once that is known", async () => {
  const outbox = useOutbox();
  outbox.keep(written("t1"), unreachable);
  outbox.keep(written("t2", { roomId: "other" }), unreachable);
  expect(await outbox.settled("t1")).toBe(true);

  let answer: () => void;
  const sending = outbox.flush(async ({ clientToken }) => {
    await new Promise<void>((resolve) => (answer = resolve));
    if (clientToken === "t2") throw { status: 500 };
  });
  await vi.waitFor(() => expect(outbox.queue.value[0]!.trying).toBe(true));
  // Another window waits for it too.
  const other = useOutbox();
  other.refresh();
  const heard = vi.fn();
  void outbox.settled("t1").then(heard);
  void other.settled("t1").then(heard);
  await new Promise((resolve) => setTimeout(resolve));
  expect(heard).not.toHaveBeenCalled();

  answer!();
  await vi.waitFor(() =>
    expect(outbox.queue.value).toMatchObject([{ clientToken: "t2", trying: true }]),
  );
  other.refresh();
  await vi.waitFor(() => expect(heard.mock.calls).toEqual([[false], [false]]));

  const failed = outbox.settled("t2");
  answer!();
  await sending;
  expect(await failed).toBe(true);
});

it("does not take one for being sent after the window that sent it has gone", async () => {
  locks();
  const before = useOutbox();
  before.keep(written("t1"), unreachable);
  localStorage.setItem(outboxKey, JSON.stringify([{ ...before.queue.value[0], trying: true }]));
  const outbox = useOutbox();
  outbox.restore();
  await vi.waitFor(() => expect(outbox.queue.value[0]!.trying).toBeUndefined());
  expect(outbox.waitingIn("room")).toHaveLength(1);
});
