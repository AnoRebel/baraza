// @vitest-environment jsdom
import { ApiError } from "@baraza/types";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { computed, effectScope, nextTick, ref, shallowRef, watch, type EffectScope } from "vue";

/*
 * Which messages have been on the reader's screen, and telling the server.
 *
 * The page is a list 400 pixels high, with each message placed in it by hand,
 * since nothing is laid out here. An observer that says what is in the list is
 * played by the test as well.
 */

type Listed = { id: string; sender: string; removed: boolean };

const user = ref<{ id: string; address: string } | null>(null);
/** What the server was told, a request at a time. */
let told: { room: string; ids: string[] }[];
let answer: () => Promise<void>;

vi.stubGlobal("ref", ref);
vi.stubGlobal("shallowRef", shallowRef);
vi.stubGlobal("computed", computed);
vi.stubGlobal("watch", watch);
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useRooms", () => ({
  markSeen(room: string, ids: string[]) {
    told.push({ room, ids });
    return answer();
  },
}));

let observers: { rows: Set<Element>; notify: IntersectionObserverCallback }[];
class Observer {
  rows = new Set<Element>();
  constructor(public notify: IntersectionObserverCallback) {
    observers.push(this);
  }
  observe(row: Element) {
    this.rows.add(row);
  }
  disconnect() {
    observers = observers.filter((one) => one !== (this as unknown));
  }
}
vi.stubGlobal("IntersectionObserver", Observer);

let scope: EffectScope;
let list: HTMLElement;
let over: Element[];
let hidden: boolean;
let returned: number;
const messages = ref<Listed[]>([]);
const member = ref(true);
const room = ref("a");
/** Where each message is, from the top of the list, and how tall. */
let places: Record<string, { top: number; height: number }>;

const box = (top: number, height: number) =>
  ({ top, height, bottom: top + height, left: 0, width: 300 }) as DOMRect;

function row(id: string) {
  const element = document.createElement("div");
  element.dataset.messageId = id;
  element.getBoundingClientRect = () => box(places[id]!.top, places[id]!.height);
  return element;
}

/** Says which rows are in the list, as the browser does after they moved. */
function looked() {
  for (const { rows, notify } of observers) {
    const entries = [...rows].map((target) => {
      const { top, height } = places[(target as HTMLElement).dataset.messageId!]!;
      return { target, isIntersecting: top < 400 && top + height > 0 };
    });
    notify(entries as IntersectionObserverEntry[], undefined as never);
  }
}

const said = (id: string): Listed => ({ id, sender: "asha@baraza.example", removed: false });

async function show(...ids: string[]) {
  list.replaceChildren(...ids.map(row));
  messages.value = ids.map(said);
  await nextTick();
  looked();
}

/** Whichever messages the server has been told of, in one list. */
const reported = () => told.flatMap(({ ids }) => ids);

let seen: ReturnType<(typeof import("./useSeen"))["useSeen"]>;
let sight: ReturnType<(typeof import("./useInSight"))["useInSight"]>;

beforeEach(async () => {
  vi.useFakeTimers();
  vi.resetModules();
  user.value = { id: "1", address: "me@baraza.example" };
  told = [];
  answer = () => Promise.resolve();
  observers = [];
  places = {};
  over = [];
  hidden = false;
  returned = 0;
  messages.value = [];
  member.value = true;
  room.value = "a";
  Object.defineProperty(document, "hidden", { get: () => hidden, configurable: true });
  document.elementsFromPoint = () => [...over, list, document.body];
  list = document.createElement("div");
  list.getBoundingClientRect = () => box(0, 400);
  document.body.replaceChildren(list);

  const { useSeen } = await import("./useSeen");
  vi.stubGlobal("useSeen", useSeen);
  const { useInSight } = await import("./useInSight");
  scope = effectScope();
  scope.run(() => {
    seen = useSeen();
    seen.open();
    sight = useInSight(
      ref(list),
      room,
      () => (member.value ? messages.value : []),
      () => (returned += 1),
    );
  });
});

afterEach(() => {
  scope.stop();
  vi.useRealTimers();
});

/** Lets time pass, and what is waiting be sent. */
const wait = (time: number) => vi.advanceTimersByTimeAsync(time);
/** Longer than a message has to stay and a report takes to go. */
const long = 3000;

describe("on the screen", () => {
  it("is at least half of the message", async () => {
    places = {
      above: { top: -51, height: 100 },
      half: { top: -50, height: 100 },
      whole: { top: 100, height: 100 },
      below: { top: 351, height: 100 },
      away: { top: 900, height: 100 },
    };
    await show("above", "half", "whole", "below", "away");
    await wait(long);
    expect(reported()).toEqual(["half", "whole"]);
  });

  it("is half of the list, for a message taller than it", async () => {
    places = { tall: { top: 201, height: 2000 } };
    await show("tall");
    await wait(long);
    expect(reported()).toEqual([]);
    places.tall = { top: -1800, height: 2000 };
    await wait(long);
    expect(reported()).toEqual(["tall"]);
  });

  it("is for about half a second, so not in passing", async () => {
    places = { passing: { top: 0, height: 100 } };
    await show("passing");
    await wait(400);
    places.passing = { top: -500, height: 100 };
    looked();
    await wait(long);
    expect(reported()).toEqual([]);

    // The time starts anew, however often it goes by.
    for (let n = 0; n < 5; n += 1) {
      places.passing = { top: 0, height: 100 };
      looked();
      await wait(300);
      places.passing = { top: -500, height: 100 };
      looked();
      await wait(50);
    }
    await wait(long);
    expect(reported()).toEqual([]);

    places.passing = { top: 0, height: 100 };
    looked();
    await wait(1000);
    await wait(1000);
    expect(reported()).toEqual(["passing"]);
  });

  it("is not while the page is hidden, nor is the time before that kept", async () => {
    places = { one: { top: 0, height: 100 } };
    await show("one");
    await wait(400);
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    // Back before the next look.
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
    await wait(400);
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    await wait(long);
    expect(reported()).toEqual([]);
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
    await wait(long);
    expect(reported()).toEqual(["one"]);
  });

  it("is not behind something over the list", async () => {
    places = { one: { top: 0, height: 100 } };
    const panel = document.createElement("aside");
    over = [panel];
    await show("one");
    await wait(long);
    expect(reported()).toEqual([]);
    over = [];
    await wait(long);
    expect(reported()).toEqual(["one"]);
  });

  it("is not hidden by the way back to the latest, only by what lies over both", async () => {
    places = { one: { top: 0, height: 100 }, two: { top: 100, height: 100 } };
    const back = document.createElement("div");
    back.dataset.wayBack = "";
    const button = back.appendChild(document.createElement("button"));
    over = [button];
    await show("one");
    await wait(long);
    expect(reported()).toEqual(["one"]);

    over = [document.createElement("aside"), button];
    await show("one", "two");
    await wait(long);
    expect(reported()).toEqual(["one"]);
    over = [button, document.createElement("aside")];
    await wait(long);
    expect(reported()).toEqual(["one"]);
  });

  it("holds for a message that has just arrived", async () => {
    places = { one: { top: 0, height: 100 }, two: { top: 100, height: 100 } };
    await show("one");
    await wait(long);
    list.append(row("two"));
    messages.value = [...messages.value, said("two")];
    await nextTick();
    looked();
    await wait(long);
    expect(told).toEqual([
      { room: "a", ids: ["one"] },
      { room: "a", ids: ["two"] },
    ]);
  });

  it("is watched by one observer, whatever the list holds", async () => {
    places = Object.fromEntries(
      Array.from({ length: 50 }, (_, n) => [`m${n}`, { top: n * 100, height: 100 }]),
    );
    await show(...Object.keys(places));
    expect(observers).toHaveLength(1);
    await show("m1", "m2");
    expect(observers).toHaveLength(1);
  });

  it("says once that the list is back, if something arrived meanwhile", async () => {
    over = [document.createElement("aside")];
    await wait(long);
    over = [];
    await wait(long);
    expect(returned).toBe(0);
    over = [document.createElement("aside")];
    sight();
    await wait(long);
    expect(returned).toBe(0);
    over = [];
    await wait(long);
    expect(returned).toBe(1);
  });
});

describe("what is told", () => {
  it("leaves out the reader's own and what was deleted", async () => {
    places = { mine: { top: 0, height: 50 }, gone: { top: 50, height: 50 } };
    list.replaceChildren(row("mine"), row("gone"));
    messages.value = [
      { ...said("mine"), sender: "me@baraza.example" },
      { ...said("gone"), removed: true },
    ];
    await nextTick();
    looked();
    await wait(long);
    expect(told).toEqual([]);
  });

  it("is nothing for somebody only looking in, until they join", async () => {
    member.value = false;
    places = { one: { top: 0, height: 100 } };
    await show("one");
    await wait(long);
    expect(told).toEqual([]);
    member.value = true;
    await nextTick();
    looked();
    await wait(long);
    expect(reported()).toEqual(["one"]);
  });

  it("goes together, and each once until the conversation is opened again", async () => {
    places = {
      one: { top: 0, height: 100 },
      two: { top: 100, height: 100 },
      three: { top: 200, height: 100 },
    };
    await show("one", "two", "three");
    await wait(long);
    expect(told).toEqual([{ room: "a", ids: ["one", "two", "three"] }]);

    await show("one", "two", "three");
    await wait(long);
    expect(told).toHaveLength(1);

    seen.open();
    await wait(long);
    expect(told).toHaveLength(2);
  });

  it("is tried again when it did not arrive", async () => {
    answer = () => Promise.reject(new Error("no connection"));
    seen.add("a", "one");
    await wait(2000);
    expect(told).toHaveLength(1);
    answer = () => Promise.resolve();
    seen.add("a", "two");
    await wait(60_000);
    expect(
      told
        .slice(1)
        .flatMap(({ ids }) => ids)
        .sort(),
    ).toEqual(["one", "two"]);
    await wait(60_000);
    expect(told).toHaveLength(2);
  });

  it("is tried again when the server is busy, and not when it says no", async () => {
    for (const [code, status, times] of [
      ["rate-limited", 429, 2],
      ["internal", 500, 2],
      ["forbidden", 403, 1],
      ["not-found", 404, 1],
      ["invalid", 400, 1],
    ] as const) {
      told = [];
      answer = () => Promise.reject(new ApiError({ code, message: "no" }, status));
      seen.add("a", code);
      await wait(2000);
      answer = () => Promise.resolve();
      await wait(60_000);
      expect(told, code).toHaveLength(times);
    }
  });

  it("goes at once when the page is hidden or the conversation is left", async () => {
    seen.add("a", "one");
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    expect(told).toEqual([{ room: "a", ids: ["one"] }]);

    seen.add("a", "two");
    seen.open();
    seen.add("b", "three");
    expect(told).toEqual([
      { room: "a", ids: ["one"] },
      { room: "a", ids: ["two"] },
    ]);
    await wait(2000);
    expect(told.at(-1)).toEqual({ room: "b", ids: ["three"] });
  });

  it("goes in parts when there is more than one request may say", async () => {
    for (let n = 0; n < 510; n += 1) seen.add("a", `m${n}`);
    await wait(2000);
    expect(told.map(({ ids }) => ids.length)).toEqual([500, 10]);
    expect(new Set(reported()).size).toBe(510);
  });

  it("is dropped when somebody else signs in", async () => {
    let refuse = (_: Error) => {};
    answer = () => new Promise((_, reject) => (refuse = reject));
    seen.add("a", "one");
    await wait(2000);
    expect(told).toHaveLength(1);
    seen.add("a", "two");
    user.value = { id: "2", address: "other@baraza.example" };
    refuse(new Error("no connection"));
    await wait(60_000);
    expect(told).toHaveLength(1);
  });
});
