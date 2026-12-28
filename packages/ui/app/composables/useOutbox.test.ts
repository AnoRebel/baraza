// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from "vitest";
import { computed, ref } from "vue";

import { useOutbox } from "./useOutbox";

const user = ref({ address: "@amina@hapa.example" });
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

beforeEach(() => {
  localStorage.clear();
  user.value = { address: "@amina@hapa.example" };
});

// It may only be known not to have gone once somebody else is signed in.
it("holds a message for whoever wrote it", () => {
  const outbox = useOutbox();
  const author = user.value.address;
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
