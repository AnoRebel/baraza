import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import english from "../../../../packages/ui/locales/en.json";
import {
  alone,
  cutShort,
  type KeptReply,
  lettingGo,
  signedIn,
  signedOut,
  waitingFor,
  words,
} from "../lib/keptReplies";
import { act, actionsFor, answer, conversationAt, type NotificationData } from "./actions";

/*
 * What can be done from a notification, and above all where the words of a
 * reply are at every moment: on the device before they are sent, and until the
 * server is known to have them.
 */

/** The browser's caches, as far as this uses them. */
class Caches {
  held = new Map<string, Map<string, string>>();
  full = false;
  open = async (name: string) => {
    const cache = this.held.get(name) ?? new Map<string, string>();
    this.held.set(name, cache);
    return {
      put: async (at: string, response: Response) => {
        if (this.full) throw new DOMException("full", "QuotaExceededError");
        cache.set(at, await response.text());
      },
      delete: async (at: string) => cache.delete(at),
      keys: async () => [...cache.keys()],
      match: async (at: string) => (cache.has(at) ? new Response(cache.get(at)) : undefined),
    };
  };
  has = async (name: string) => this.held.has(name);
}

const amina = "amina-id";
let store: Caches;
let asked: Array<{ path: string; body?: { body: string; clientToken: string; from: string } }>;
/** What the server says of who is signed in, and then to each try. */
let me: () => Response | Promise<Response>;
let answers: Array<() => Response | Promise<Response>>;

const says = (status: number, body: unknown) => () => Response.json(body, { status });
const lost = () => Promise.reject(new TypeError("Failed to fetch"));
const portal = () => new Response("<html>Welcome to the hotel</html>", { status: 200 });

const to = (more: Partial<NotificationData> = {}): NotificationData => ({
  person: amina,
  room: "r1",
  event: "$e1",
  ...more,
});
const kept = (thread?: string, person = amina, again = () => {}) =>
  waitingFor(person, "r1", thread, again);
const tries = () => asked.filter(({ path }) => path.endsWith("/answer"));

beforeEach(async () => {
  store = new Caches();
  vi.stubGlobal("caches", store);
  asked = [];
  me = says(200, { id: amina });
  answers = [says(201, { id: "$new" })];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (path === "/api/me") return me();
    asked.push({ path, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    return answers.shift()!();
  });
  await signedIn(amina, {});
});
afterEach(() => vi.unstubAllGlobals());

describe("what a notification offers", () => {
  const word = { ...actionsWords(), reply: "Jibu", writeReply: "Andika jibu" };
  function actionsWords() {
    return { markRead: "Mark as read", decline: "Decline" } as Awaited<ReturnType<typeof words>>;
  }

  it("a reply and Mark as read, for a message whose words are shown", () => {
    const offered = actionsFor({ room: "r1", event: "$e1", person: amina, reply: true }, word);
    expect(offered).toEqual([
      { action: "reply", type: "text", title: "Jibu", placeholder: "Andika jibu" },
      { action: "read", title: "Mark as read" },
    ]);
  });

  it("Decline, for a call", () => {
    const offered = actionsFor({ room: "r1", call: "c1", person: amina }, word);
    expect(offered).toEqual([{ action: "decline", title: "Decline" }]);
  });

  it.each([
    ["a message whose words are hidden", { room: "r1", event: "$e1", person: amina }],
    ["an event", { room: "r1", person: amina }],
    ["nothing readable", {}],
  ])("nothing, for %s", (_, payload) => {
    expect(actionsFor(payload, word)).toEqual([]);
  });
});

describe("the words on it", () => {
  it("are English until the page has given any, and then the page's", async () => {
    store.held.clear();
    const { reply, decline, ...others } = await words();
    expect([reply, decline]).toEqual([english.action.reply, english.calls.decline]);
    expect(english.notification.actions).toMatchObject(others);

    await signedIn(amina, { reply: "Jibu" });
    expect(await words()).toMatchObject({ reply: "Jibu", decline: english.calls.decline });

    // Opened with no connection, a page may have no words to give.
    await signedIn(amina);
    expect(await words()).toMatchObject({ reply: "Jibu" });
  });
});

describe("a reply that arrives", () => {
  it("is on the device before it is sent, and gone from it after", async () => {
    let before: string[] = [];
    answers = [
      () => {
        before = [...store.held.get("baraza-replies")!.values()];
        return Response.json({ id: "$new" }, { status: 201 });
      },
    ];
    expect(await answer(to({ thread: "$root" }), "on my way")).toBeUndefined();
    expect(JSON.parse(before[0]!)).toMatchObject({
      person: amina,
      room: "r1",
      thread: "$root",
      text: "on my way",
      state: "sending",
    });
    expect(asked).toEqual([
      {
        path: "/api/rooms/r1/messages/%24e1/answer",
        body: { body: "on my way", clientToken: JSON.parse(before[0]!).token, from: amina },
      },
    ]);
    expect(await kept("$root")).toEqual([]);
  });

  it("at the second try has the token of the first", async () => {
    answers = [lost, says(201, { id: "$new" })];
    expect(await answer(to(), "on my way")).toBeUndefined();
    expect(tries()).toHaveLength(2);
    expect(tries()[1]).toEqual(tries()[0]);
    expect(await kept()).toEqual([]);
  });
});

describe("a reply that does not", () => {
  const notSent = { title: "replyNotSent", detail: "openToTryAgain" };
  const signedOutSaid = { title: "replyNotSent", detail: "signedOut" };
  const unsure = { title: "replyMaybeNotSent", detail: "checkConversation" };

  it.each([
    ["is refused", {}, [says(403, { message: "no" })], notSent, "failed", 1],
    ["comes to a server that does not know the way", {}, [says(404, {})], notSent, "failed", 1],
    ["is lost twice", {}, [lost, lost], unsure, "unsure", 2],
    ["is lost, and then refused", {}, [lost, says(403, {})], unsure, "unsure", 2],
    ["meets a failing server", {}, [says(502, {}), says(502, {})], unsure, "unsure", 2],
    ["is answered by something else", {}, [portal, portal], unsure, "unsure", 2],
    ["is said to be there by no message", {}, [says(201, {}), says(201, {})], unsure, "unsure", 2],
    ["finds the session ended", {}, [says(401, {})], signedOutSaid, "failed", 1],
    ["finds somebody else signed in by now", {}, [says(412, {})], signedOutSaid, "failed", 1],
    [
      "is lost, and then finds somebody else signed in",
      {},
      [lost, says(412, {})],
      { title: "replyMaybeNotSent", detail: "signedOut" },
      "unsure",
      2,
    ],
    ["is lost on its way elsewhere", { hostedElsewhere: true }, [lost], unsure, "unsure", 1],
    [
      "is refused elsewhere, or timed out there",
      { hostedElsewhere: true },
      [says(409, { message: "their words" })],
      unsure,
      "unsure",
      1,
    ],
  ])("and %s, is kept, and said", async (_, more, given, said, state, count) => {
    answers = given;
    expect(await answer(to(more), "on my way")).toEqual(said);
    expect(tries()).toHaveLength(count);
    expect(await kept()).toMatchObject([{ text: "on my way", state }]);
  });

  it.each([
    ["nobody is signed in", says(401, {}), signedOutSaid],
    ["somebody else is", says(200, { id: "juma-id" }), signedOutSaid],
    ["the server cannot be reached", lost, notSent],
    ["something answers in its place", portal, notSent],
  ])("is not even sent when %s", async (_, given, said) => {
    me = given;
    expect(await answer(to(), "on my way")).toEqual(said);
    expect(asked).toEqual([]);
    expect(await kept()).toMatchObject([{ text: "on my way", state: "failed" }]);
    // Whoever else is here is not given it.
    expect(await kept(undefined, "juma-id")).toEqual([]);
  });

  it("does not take the place of an earlier one", async () => {
    answers = [says(403, {}), says(403, {})];
    vi.spyOn(Date, "now").mockReturnValueOnce(1).mockReturnValueOnce(2);
    await answer(to(), "first");
    await answer(to(), "second");
    expect((await kept()).map(({ text }) => text)).toEqual(["first", "second"]);
    await lettingGo([(await kept())[0]!.token]);
    expect((await kept()).map(({ text }) => text)).toEqual(["second"]);
  });

  it("carries its words in what is said, where the device cannot keep them", async () => {
    store.full = true;
    answers = [says(403, {})];
    expect(await answer(to(), "on my way")).toEqual({ ...notSent, words: "on my way" });
  });
});

describe("signing out", () => {
  it("forgets that person's words, and no other's", async () => {
    answers = [says(403, {}), says(403, {})];
    await answer(to(), "mine");
    me = says(200, { id: "juma-id" });
    await answer(to({ person: "juma-id" }), "Juma's");
    await signedOut(amina);
    expect(await kept()).toEqual([]);
    expect(await kept(undefined, "juma-id")).toMatchObject([{ text: "Juma's" }]);
  });

  it("while one is on its way leaves nothing behind when it fails", async () => {
    answers = [
      async () => {
        await signedOut(amina);
        return Response.json({}, { status: 401 });
      },
    ];
    expect(await answer(to(), "mine")).toEqual({ title: "replyNotSent", detail: "signedOut" });
    expect(await kept()).toEqual([]);
  });

  it("is remembered by a notification from before, until they are back", async () => {
    await signedOut(amina);
    expect(await answer(to(), "mine")).toEqual({ title: "replyNotSent", detail: "signedOut" });
    expect([asked, await kept()]).toEqual([[], []]);
    await signedIn(amina, {});
    expect(await answer(to(), "mine")).toBeUndefined();
  });
});

describe("signing out of a device with no room", () => {
  const signedOutSaid = { title: "replyNotSent", detail: "signedOut" };

  it("is remembered all the same, and shows none of their words", async () => {
    store.full = true;
    await signedOut(amina);
    expect(await answer(to(), "mine")).toEqual(signedOutSaid);
    expect(asked).toEqual([]);
    // Back, even though there is still no room to write anything down.
    await signedIn(amina, { reply: "Jibu" });
    expect(await answer(to(), "mine")).toBeUndefined();
  });

  it("while a reply is on its way shows none of it", async () => {
    store.full = true;
    answers = [
      async () => {
        await signedOut(amina);
        return Response.json({}, { status: 401 });
      },
    ];
    expect(await answer(to(), "mine")).toEqual(signedOutSaid);
  });
});

describe("a reply on its way", () => {
  it("is not given to the page, which is told when it has ended", async () => {
    let end = (_: Response) => {};
    answers = [() => new Promise<Response>((resolve) => (end = resolve))];
    const told = vi.fn();
    const sending = answer(to(), "on my way", told);
    await vi.waitFor(() => expect(tries()).toHaveLength(1));
    expect(told).toHaveBeenCalledOnce();

    const again = vi.fn();
    expect(await kept(undefined, amina, again)).toEqual([]);
    expect(await cutShort(amina)).toEqual([]);
    expect(again).not.toHaveBeenCalled();

    end(Response.json({}, { status: 403 }));
    await sending;
    await vi.waitFor(() => expect(again).toHaveBeenCalledOnce());
    expect(await kept()).toMatchObject([{ text: "on my way", state: "failed" }]);
  });

  it("may have arrived, when the browser stopped the worker in the middle", async () => {
    const left: KeptReply = {
      token: "t1",
      person: amina,
      room: "r1",
      text: "on my way",
      state: "sending",
      at: 1,
    };
    await (await store.open("baraza-replies")).put("/kept-reply/t1", Response.json(left));
    expect(await kept()).toEqual([{ ...left, state: "unsure" }]);
    // Said once, to whoever wrote it and nobody else.
    expect(await cutShort("juma-id")).toEqual([]);
    expect(await cutShort(undefined)).toEqual([]);
    expect(await cutShort(amina)).toEqual([{ ...left, state: "unsure" }]);
    expect(await cutShort(amina)).toEqual([]);
    expect(await kept()).toHaveLength(1);
  });

  it("waits to be kept while a page is taking words", async () => {
    await alone(async () => {
      void answer(to(), "on my way");
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(store.held.has("baraza-replies")).toBe(false);
    });
    await vi.waitFor(() => expect(tries()).toHaveLength(1));
  });
});

describe("the other buttons", () => {
  it.each([
    ["read", "/api/rooms/r1/messages/%24e1/seen"],
    ["decline", "/api/rooms/r1/call/decline"],
  ] as const)("%s", async (action, path) => {
    answers = [() => new Response(null, { status: 204 })];
    expect(await act(to(), action)).toBe(true);
    expect(asked).toEqual([{ path, body: { from: amina } }]);
  });

  it("do nothing as somebody else", async () => {
    me = says(200, { id: "juma-id" });
    expect(await act(to(), "read")).toBe(false);
    expect(asked).toEqual([]);
  });
});

describe("where a notification leads", () => {
  const query = (path: string) =>
    Object.fromEntries(new URL(path, "https://hapa.example").searchParams);

  it("to the message, and to the message box for Reply", () => {
    const path = conversationAt(to({ thread: "$root" }), true);
    expect(path).toMatch(/^\/rooms\/r1\?/);
    expect(query(path)).toEqual({
      at: "$e1",
      thread: "$root",
      write: "1",
      jump: expect.any(String),
    });
    expect(query(conversationAt(to(), false))).toEqual({ at: "$e1", jump: expect.any(String) });
  });

  it("to the application, when it names nothing", () => {
    expect(conversationAt({}, false)).toBe("/");
  });
});
