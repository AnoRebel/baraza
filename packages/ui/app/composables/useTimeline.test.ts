// @vitest-environment jsdom
import type { Message, MessagePage } from "@baraza/types";
import { ApiError } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, nextTick, ref, watch } from "vue";

import { useShownLive } from "./useShownLive";
import { useTimelinePlace } from "./useTimelinePlace";

/*
 * Reading a conversation back a page at a time.
 *
 * Against a stand-in for the server that pages as the real one does, so what
 * is checked is which messages end up on screen and which are held back,
 * including when an answer comes late.
 */

const pageSize = 3;

/** What each conversation holds: every event, oldest first. */
let rooms: Record<string, Message[]>;
/** What each request asked for, and a gate it waits at when there is one. */
let requests: { room: string; ask: Record<string, unknown> }[];
let gate: Promise<void> | null;

function event(sequence: number, type = "message.sent", content = {}, room = "a"): Message {
  return {
    id: `${room}${sequence}`,
    type,
    sender: "amina@baraza.example",
    sequence,
    content: { body: `Message ${sequence}`, ...content },
    sentAt: new Date(sequence * 1000).toISOString(),
    redacted: false,
  };
}

const isChange = (one: Message) =>
  ["message.edited", "message.updated", "message.deleted"].includes(one.type);

function read(
  room: string,
  ask: { before?: number; after?: number; around?: string } = {},
): MessagePage {
  const log = rooms[room]!;
  const all = log.filter((one) => !isChange(one));
  let from = Math.max(0, all.length - pageSize);
  let to = all.length;

  if (ask.before) {
    to = all.filter((one) => one.sequence < ask.before!).length;
    from = Math.max(0, to - pageSize);
  } else if (ask.after) {
    from = all.filter((one) => one.sequence <= ask.after!).length;
    to = Math.min(all.length, from + pageSize);
  } else if (ask.around) {
    const at = all.findIndex((one) => one.id === ask.around);
    if (at < 0) throw new ApiError({ code: "not-found", message: "no such message" }, 404);
    from = Math.max(0, at - 1);
    to = Math.min(all.length, at + 2);
  }

  const messages = all.slice(from, to);
  const ids = messages.map((one) => one.id);
  return {
    messages,
    changes: log.filter(
      (one) =>
        isChange(one) && ids.includes((one.content.replaces ?? one.content.redacts) as string),
    ),
    // As the server answers: always true of a page after a position.
    hasOlder: ask.after ? true : from > 0,
    hasNewer: ask.before ? true : to < all.length,
    latest: log.at(-1)?.sequence ?? 0,
  };
}

vi.stubGlobal("ref", ref);
vi.stubGlobal("computed", computed);
vi.stubGlobal("watch", watch);
vi.stubGlobal("nextTick", nextTick);
vi.stubGlobal("useShownLive", useShownLive);
vi.stubGlobal("useAuth", () => ({ user: ref({ address: "me@baraza.example" }) }));
vi.stubGlobal("useRooms", () => ({
  async messages(room: string, ask: Record<string, unknown> = {}) {
    requests.push({ room, ask });
    // Read before waiting, as an answer already on its way is.
    const page = read(room, ask);
    await gate;
    return page;
  },
}));

const { useTimeline } = await import("./useTimeline");

/** Holds every answer back until it is let go. */
function holdAnswers(): () => void {
  let release = () => {};
  gate = new Promise((resolve) => {
    release = () => {
      gate = null;
      resolve();
    };
  });
  return () => release();
}

const sequences = (events: Message[]) => events.map((one) => one.sequence);

beforeEach(() => {
  rooms = {
    a: Array.from({ length: 10 }, (_, index) => event(index + 1)),
    b: [event(1, "message.sent", {}, "b"), event(2, "message.sent", {}, "b")],
  };
  requests = [];
  gate = null;
});

/** Something said in conversation a, on the server and over the live connection. */
function say(timeline: ReturnType<typeof useTimeline>, sequence: number) {
  const said = event(sequence);
  rooms.a!.push(said);
  return timeline.receive(said);
}

describe("reading back", () => {
  it("opens on the latest page, and says where live delivery resumes", async () => {
    const timeline = useTimeline(ref("a"));
    expect(await timeline.latest()).toBe(10);
    expect(sequences(timeline.events.value)).toEqual([8, 9, 10]);
    expect(timeline.hasOlder.value).toBe(true);
    expect(timeline.hasNewer.value).toBe(false);
  });

  it("puts an older page before what is there, without repeating a message", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.older();
    expect(sequences(timeline.events.value)).toEqual([5, 6, 7, 8, 9, 10]);
    expect(timeline.hasNewer.value, "a page before a position is not a gap after it").toBe(false);

    await timeline.older();
    await timeline.older();
    expect(sequences(timeline.events.value)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);
    expect(timeline.hasOlder.value).toBe(false);

    const asked = requests.length;
    await timeline.older();
    expect(requests.length, "asked for messages before the first").toBe(asked);
  });

  it("asks from the oldest message, not from a change to one", async () => {
    rooms.a!.push(event(11, "message.edited", { replaces: "a8", body: "Edited" }));
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.older();
    expect(requests.at(-1)!.ask).toEqual({ before: 8 });
  });

  it("asks once when two scrolls overlap", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    const release = holdAnswers();
    const both = [timeline.older(), timeline.older()];
    expect(timeline.loadingMore.value).toBe(true);
    release();
    await Promise.all(both);
    expect(requests.filter((one) => one.ask.before)).toHaveLength(1);
    expect(timeline.loadingMore.value).toBe(false);
  });

  it("can be asked again after a page that could not be read", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    const whole = rooms.a!;
    delete rooms.a;
    await expect(timeline.older()).rejects.toThrow();
    expect(timeline.loadingMore.value).toBe(false);
    rooms.a = whole;
    await timeline.older();
    expect(sequences(timeline.events.value)).toEqual([5, 6, 7, 8, 9, 10]);
  });

  it("keeps the later of two edits when the earlier comes with a page", async () => {
    rooms.a!.push(event(11, "message.edited", { replaces: "a6", body: "First edit" }));
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    timeline.receive(event(12, "message.edited", { replaces: "a6", body: "Second edit" }));
    await timeline.older();
    const edits = timeline.events.value.filter((one) => one.type === "message.edited");
    expect(sequences(edits)).toEqual([11, 12]);
  });
});

describe("going to an old message", () => {
  it("replaces what is there and reports that there is more after it", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    expect(await timeline.around("a4")).toBe(true);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5]);
    expect(timeline.hasOlder.value).toBe(true);
    expect(timeline.hasNewer.value).toBe(true);
    expect(timeline.waiting.value, "messages already read are not new").toBe(0);
  });

  it("answers false and changes nothing for a message that is not there", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    expect(await timeline.around("gone")).toBe(false);
    expect(sequences(timeline.events.value)).toEqual([8, 9, 10]);
    expect(timeline.hasNewer.value).toBe(false);
  });

  it("does not call a message gone when the server could not be reached", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    delete rooms.a;
    await expect(timeline.around("a4")).rejects.toThrow();
  });

  it("keeps a message that arrived while the page was being read", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();

    // Near the end, where the page reaches the latest: it belongs in the list.
    let release = holdAnswers();
    let going = timeline.around("a9");
    say(timeline, 11);
    release();
    await going;
    expect(sequences(timeline.events.value)).toEqual([8, 9, 10, 11]);

    // Far from it: it is waiting.
    release = holdAnswers();
    going = timeline.around("a2");
    say(timeline, 12);
    release();
    await going;
    expect(sequences(timeline.events.value)).toEqual([1, 2, 3]);
    expect(timeline.waiting.value).toBe(1);
  });

  it("holds new messages back while an old page is shown, but applies changes", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a4");

    expect(say(timeline, 11)).toBe(false);
    expect(timeline.waiting.value).toBe(1);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5]);

    // The sender receives their own message twice, and a reconnection repeats.
    timeline.receive(event(11));
    expect(timeline.waiting.value).toBe(1);

    timeline.receive(event(12, "message.edited", { replaces: "a4", body: "Edited" }));
    timeline.receive(event(13, "message.deleted", { redacts: "a5" }));
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5, 12, 13]);

    // A call's start is not a message, and is not counted as one.
    timeline.receive(event(14, "call.started"));
    expect(timeline.waiting.value).toBe(1);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5, 12, 13]);
  });

  it("reads forward to the end with nothing missing", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a4");
    say(timeline, 11);

    await timeline.newer();
    expect(requests.at(-1)!.ask).toEqual({ after: 5 });
    expect(timeline.hasNewer.value).toBe(true);
    expect(timeline.waiting.value).toBe(1);

    // The page reaching the end was read before this one was said.
    const release = holdAnswers();
    const reading = timeline.newer();
    say(timeline, 12);
    release();
    await reading;

    expect(timeline.hasNewer.value).toBe(false);
    expect(timeline.waiting.value).toBe(0);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);

    expect(say(timeline, 13)).toBe(true);
    expect(timeline.events.value.at(-1)!.sequence).toBe(13);
  });

  it("does not take a page after a position as proof of older messages", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a1");
    expect(timeline.hasOlder.value).toBe(false);
    await timeline.newer();
    expect(timeline.hasOlder.value).toBe(false);
  });

  it("does not bring back a held message the server no longer has", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a7");
    say(timeline, 11);
    say(timeline, 12);
    // Its lifetime ran out while it waited.
    rooms.a = rooms.a!.filter((one) => one.id !== "a11");
    await timeline.newer();
    await timeline.newer();
    expect(timeline.hasNewer.value).toBe(false);
    expect(sequences(timeline.events.value)).toEqual([6, 7, 8, 9, 10, 12]);
  });

  it("clears what is waiting on returning to the latest", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a4");
    say(timeline, 11);
    await timeline.latest();
    expect(timeline.waiting.value).toBe(0);
    expect(timeline.hasNewer.value).toBe(false);
    expect(sequences(timeline.events.value)).toEqual([9, 10, 11]);
  });
});

describe("a late answer", () => {
  it("does not land in another conversation", async () => {
    const room = ref("a");
    const timeline = useTimeline(room);
    await timeline.latest();

    for (const ask of [
      () => timeline.latest(),
      () => timeline.older(),
      () => timeline.around("a4"),
    ]) {
      room.value = "a";
      await timeline.latest();
      const release = holdAnswers();
      const late = ask();
      room.value = "b";
      expect(timeline.events.value, "the last conversation is still shown").toEqual([]);
      release();
      await late;
      await nextTick();
      expect(timeline.events.value).toEqual([]);
      expect(timeline.loadingMore.value).toBe(false);
    }

    await timeline.latest();
    expect(timeline.events.value.map((one) => one.id)).toEqual(["b1", "b2"]);
  });

  it("does not add an older page to a list replaced since", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    const release = holdAnswers();
    const late = timeline.older();
    const going = timeline.around("a2");
    release();
    await Promise.all([late, going]);
    expect(sequences(timeline.events.value)).toEqual([1, 2, 3]);
  });
});

describe("a message of the reader's own", () => {
  const mine = (sequence: number) => ({ ...event(sequence), sender: "me@baraza.example" });

  it("is held back like any other, but is not counted as waiting", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    await timeline.around("a4");

    rooms.a!.push(mine(11));
    expect(timeline.receive(mine(11))).toBe(false);
    expect(timeline.waiting.value).toBe(0);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5]);

    say(timeline, 12);
    expect(timeline.waiting.value).toBe(1);

    await timeline.latest();
    expect(sequences(timeline.events.value)).toEqual([10, 11, 12]);
  });
});

describe("a move overtaken by another", () => {
  function reading(list: HTMLElement | null = null) {
    const timeline = useTimeline(ref("a"));
    const place = useTimelinePlace(ref(list), ref(null), timeline, ref(false), () => {});
    return { timeline, place };
  }

  it("does not bring in the page it asked for", async () => {
    const { timeline, place } = reading();
    await timeline.latest();

    for (const ask of [() => timeline.around("a2"), () => timeline.older()]) {
      place.start();
      const release = holdAnswers();
      const late = ask();
      // To something already loaded, which asks for nothing.
      const move = place.start();
      expect(timeline.loadingMore.value).toBe(false);
      place.end(move);
      release();
      await late;
      expect(sequences(timeline.events.value)).toEqual([8, 9, 10]);
    }

    await timeline.older();
    expect(sequences(timeline.events.value)).toEqual([5, 6, 7, 8, 9, 10]);
  });

  it("loses nothing that arrived meanwhile", async () => {
    const { timeline, place } = reading();
    await timeline.latest();
    let release = holdAnswers();
    let late = timeline.around("a2") as Promise<unknown>;
    say(timeline, 11);
    place.start();
    release();
    await late;
    expect(sequences(timeline.events.value)).toEqual([8, 9, 10, 11]);

    await timeline.around("a2");
    release = holdAnswers();
    late = timeline.latest();
    say(timeline, 12);
    place.start();
    release();
    await late;
    expect(sequences(timeline.events.value)).toEqual([1, 2, 3]);
    expect(timeline.waiting.value).toBe(1);
  });

  it("still reads again what a gap in the connection lost", async () => {
    const list = document.createElement("div");
    list.innerHTML = '<div id="message-a4" data-message-id="a4"></div>';
    document.body.append(list);
    const { timeline, place } = reading(list);
    await timeline.latest();
    await timeline.around("a4");
    place.end(place.start());

    // Never delivered: only reading the page again shows it.
    rooms.a!.push(event(11, "message.edited", { replaces: "a4", body: "Edited" }));
    const release = holdAnswers();
    const again = place.reread();
    const move = place.start();
    release();
    await nextTick();
    place.end(move);
    expect(await again).toBe(true);
    expect(sequences(timeline.events.value)).toEqual([3, 4, 5, 11]);
    list.remove();
  });
});

describe("saying what was shown as it arrived", () => {
  /** Sends a mark, and answers with the ids that went with each request. */
  async function mark(
    timeline: ReturnType<typeof useTimeline>,
    moved = false,
    answer = () => Promise.resolve(),
    inView = true,
  ) {
    const sent: string[][] = [];
    await timeline.reportShown(
      () => inView,
      moved,
      (ids) => {
        sent.push(ids);
        return answer();
      },
    );
    return sent;
  }

  it("names what came live, once, and nothing from a page", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    expect(await mark(timeline, true)).toEqual([[]]);
    say(timeline, 11);
    say(timeline, 12);
    say(timeline, 12);
    expect(await mark(timeline, true)).toEqual([["a11", "a12"]]);
    // Nothing new, and a mark that is there already: nothing is sent.
    expect(await mark(timeline)).toEqual([]);
  });

  it("leaves out the reader's own, and changes to messages", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    timeline.receive({ ...event(11), sender: "me@baraza.example" });
    timeline.receive(event(12, "message.edited", { replaces: "a10" }));
    expect(await mark(timeline)).toEqual([]);
  });

  it("keeps back what is held below an old page until it joins the list", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.around("a8");
    timeline.receive(event(11));
    expect(timeline.waiting.value).toBe(1);
    expect(await mark(timeline)).toEqual([]);
    await timeline.newer();
    expect(await mark(timeline)).toEqual([["a11"]]);
  });

  it("moves the mark alone while the list is out of sight", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    say(timeline, 11);
    expect(await mark(timeline, true, undefined, false)).toEqual([[]]);
    expect(await mark(timeline, false, undefined, false)).toEqual([]);
    expect(await mark(timeline)).toEqual([["a11"]]);
  });

  it("goes even when the mark is there already", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    say(timeline, 11);
    expect(await mark(timeline, false)).toEqual([["a11"]]);
  });

  it("says again with the next mark what could not be said", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    say(timeline, 11);
    await expect(
      mark(timeline, true, () => Promise.reject(new Error("no connection"))),
    ).rejects.toThrow();
    say(timeline, 12);
    expect(await mark(timeline, true)).toEqual([["a11", "a12"]]);
  });

  it("goes in parts when there is more than one mark can say", async () => {
    const timeline = useTimeline(ref("a"));
    await timeline.latest();
    for (let sequence = 11; sequence <= 520; sequence += 1) timeline.receive(event(sequence));
    const sent = await mark(timeline, true);
    expect(sent.map((ids) => ids.length)).toEqual([500, 10]);
    expect(new Set(sent.flat()).size).toBe(510);
  });
});
