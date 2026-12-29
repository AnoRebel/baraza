import { describe, expect, it } from "vitest";

import {
  afterFailure,
  afterSending,
  afterUnsending,
  asLeft,
  belongsTo,
  holdsUp,
  readFailure,
  retried,
  sendOrder,
  stillWaiting,
  whatBecame,
  type Queued,
} from "./outbox";

function queued(overrides: Partial<Queued> = {}): Queued {
  return {
    clientToken: "token-1",
    roomId: "room-1",
    body: "Habari",
    attachmentIds: [],
    composedAt: 1000,
    ...overrides,
  };
}

describe("what a failure means", () => {
  /*
   * The distinction the whole queue rests on.
   *
   * A network that dropped will come back, and the message should wait for it.
   * A server that read the message and said no will say no again, and queueing
   * it means somebody watches their own message retry forever.
   */
  it("treats an unreachable server as worth waiting for", () => {
    // What fetch rejects with when there is nothing to reach: no status,
    // because no response was ever received.
    expect(readFailure(new TypeError("Failed to fetch"))).toBe("unreachable");
    expect(readFailure(new Error("network error"))).toBe("unreachable");
  });

  it("treats a refusal as final", () => {
    for (const status of [400, 403, 404, 409, 422]) {
      expect(readFailure({ status })).toBe("refused");
    }
  });

  /*
   * A server that failed is not a server that refused.
   *
   * A 500 means it read the request and could not complete it — a restart, a
   * database blip, a deploy. The same message a minute later may well work,
   * and discarding it would lose something that was going to send.
   */
  it("treats a server failure as worth waiting for", () => {
    for (const status of [500, 502, 503, 504]) {
      expect(readFailure({ status })).toBe("unreachable");
    }
  });
});

const answered = (status: number) => ({ status });

describe("what becomes of a message that did not go", () => {
  it("waits where the server was not reached, failed, or wants time", () => {
    for (const cause of [new TypeError("Failed to fetch"), { status: 500 }, { status: 429 }]) {
      expect(whatBecame(cause)).toBe("waiting");
    }
  });

  // "See other" says that it was taken, or may have been.
  it("is not sent again by itself where the answer was found elsewhere", () => {
    expect(whatBecame({ status: 303, code: "unavailable" })).toBe("unsure");
    expect(whatBecame({ status: 303 })).toBe("unsure");
  });

  // Whoever wrote it may sign in again, and it is theirs to send.
  it("waits where its writer has been signed out, or somebody else is signed in", () => {
    for (const status of [401, 412]) {
      expect(whatBecame({ status })).toBe("waiting");
      expect(whatBecame({ status }, true)).toBe("waiting");
    }
  });

  it("holds up the rest as far as the rest would meet the same", () => {
    // Nobody was there, or it is about whoever is asking.
    for (const cause of [new TypeError("Failed to fetch"), ...[401, 412, 429].map(answered)]) {
      expect(holdsUp(cause)).toBe("everything");
    }
    // The server was there, and had trouble with this one.
    for (const status of [500, 503]) expect(holdsUp({ status })).toBe("conversation");
    for (const status of [400, 403, 404, 409, 422]) expect(holdsUp({ status })).toBe("nothing");
  });

  it("is refused where the server said no", () => {
    for (const status of [400, 403, 404, 409, 422]) {
      expect(whatBecame({ status })).toBe("refused");
    }
    expect(whatBecame({ status: 403 }, true)).toBe("refused");
  });

  // Another baraza has nothing to know a second try by. This server says 409
  // both when that one refused and when it was not heard from in time.
  it("may have gone where another baraza hosts the conversation", () => {
    for (const cause of [new TypeError("Failed to fetch"), { status: 502 }, { status: 409 }]) {
      expect(whatBecame(cause, true)).toBe("unsure");
    }
  });
});

describe("the queue after an attempt", () => {
  it("keeps a waiting message however often it was tried", () => {
    let queue = [queued()];
    for (let tries = 0; tries < 50; tries += 1) {
      queue = afterFailure(queue, "token-1", new TypeError("Failed to fetch"));
    }
    expect(queue).toEqual([queued()]);
    expect(stillWaiting(queue, "token-1")).toBe(true);
  });

  it("keeps a refused message, and does not send it by itself", () => {
    const after = afterFailure([queued()], "token-1", { status: 403 });
    expect(after).toEqual([{ ...queued(), state: "refused", status: 403 }]);
    expect(stillWaiting(after, "token-1")).toBe(false);
  });

  it("sends it again, with the token it had, once somebody asks", () => {
    const refused = afterFailure([queued()], "token-1", { status: 403 });
    const after = retried(refused, "token-1", false);
    expect(after).toEqual([{ ...queued(), remote: false }]);
    expect(stillWaiting(after, "token-1")).toBe(true);
    // Not known now where the conversation is hosted: as it was found to be.
    const elsewhere = [queued({ state: "unsure", remote: true })];
    expect(retried(elsewhere, "token-1")).toEqual([queued({ remote: true })]);
  });

  it("does not know about one that was on its way when the application closed", () => {
    const left = asLeft([queued({ state: "sending", remote: true }), queued({ state: "refused" })]);
    expect(left.map(({ state }) => state)).toEqual(["unsure", "refused"]);
  });

  it("leaves the other messages alone", () => {
    const queue = [queued(), queued({ clientToken: "token-2", body: "Asante" })];
    const after = afterFailure(queue, "token-1", { status: 403 });

    expect(after[1]).toBe(queue[1]);
  });

  /*
   * A caller holding the queue for a render is not changed underneath it.
   *
   * Mutating in place would move messages out of a list Vue is already
   * displaying, which is how a row disappears mid-scroll.
   */
  it("does not alter the queue it was given", () => {
    const queue = [queued()];
    afterFailure(queue, "token-1", { status: 403 });

    expect(queue[0]!.state).toBeUndefined();
  });
});

describe("the queue after a send", () => {
  /*
   * Removed by token, not by position.
   *
   * The queue can be added to while a request is in flight — somebody keeps
   * typing — and removing an index would drop whatever had moved into it.
   */
  it("removes the message that was sent, wherever it now sits", () => {
    const queue = [
      queued({ clientToken: "added-while-sending" }),
      queued({ clientToken: "token-1" }),
    ];

    const after = afterSending(queue, "token-1");

    expect(after).toHaveLength(1);
    expect(after[0]!.clientToken).toBe("added-while-sending");
  });
});

describe("the order things are sent in", () => {
  /*
   * Somebody's own sentences arrive in the order they wrote them.
   *
   * Sending newest first would reorder a train of thought into nonsense, which
   * reads as incoherence rather than as a delay.
   */
  it("sends oldest first", () => {
    const queue = [
      queued({ clientToken: "third", composedAt: 3000 }),
      queued({ clientToken: "first", composedAt: 1000 }),
      queued({ clientToken: "second", composedAt: 2000 }),
    ];

    expect(sendOrder(queue).map((message) => message.clientToken)).toEqual([
      "first",
      "second",
      "third",
    ]);
  });

  it("does not reorder the queue it was given", () => {
    const queue = [
      queued({ clientToken: "third", composedAt: 3000 }),
      queued({ clientToken: "first", composedAt: 1000 }),
    ];

    sendOrder(queue);

    expect(queue[0]!.clientToken).toBe("third");
  });
});

describe("withdrawing a message", () => {
  it("removes the one that was withdrawn", () => {
    const queue = [queued(), queued({ clientToken: "token-2" })];

    const after = afterUnsending(queue, "token-1");

    expect(after).toHaveLength(1);
    expect(after[0]!.clientToken).toBe("token-2");
  });

  it("does not alter the queue it was given", () => {
    const queue = [queued()];
    afterUnsending(queue, "token-1");

    expect(queue).toHaveLength(1);
  });

  /*
   * The race that makes this more than a filter.
   *
   * A flush reads the queue once and sends through it. Somebody who withdraws
   * a message while the one before it is still in flight has to be obeyed —
   * otherwise unsend works only when nothing is happening, which is precisely
   * when nobody needs it.
   */
  it("is noticed by a send that was already under way", () => {
    const queue = [queued({ clientToken: "first" }), queued({ clientToken: "second" })];

    // "first" is in flight; "second" is withdrawn meanwhile.
    const after = afterUnsending(queue, "second");

    expect(stillWaiting(after, "first")).toBe(true);
    expect(stillWaiting(after, "second")).toBe(false);
  });
});

/*
 * A queue outlives a change of server or of account — the desktop client
 * switches server without reloading, and a browser can sign somebody else in.
 * A room's identifier means nothing on another server, and a message is its
 * author's: sent anywhere else it would be refused and lost, or posted as the
 * wrong person.
 */
describe("whose queue it is", () => {
  const amina = queued({ clientToken: "a", author: "amina@one.example" });
  const baraka = queued({ clientToken: "b", author: "baraka@two.example" });
  const older = queued({ clientToken: "c" });
  const person = (address: string, id = "somebody") => ({ id, address });

  it("sends a message only as the person, on the server, it was written for", () => {
    expect(belongsTo([amina, baraka], person("amina@one.example"))).toEqual([amina]);
    expect(belongsTo([amina, baraka], person("amina@two.example"))).toEqual([]);
  });

  it("keeps the rest waiting rather than dropping it", () => {
    expect(belongsTo([amina, baraka], undefined)).toEqual([]);
  });

  it("still sends what was queued before authors were recorded", () => {
    expect(belongsTo([older, baraka], person("amina@one.example"))).toEqual([older]);
  });

  it("goes by the account where it was kept, whoever has the address now", () => {
    const hers = queued({ author: "amina@one.example", account: "amina" });
    expect(belongsTo([hers], person("mama.amina@one.example", "amina"))).toEqual([hers]);
    expect(belongsTo([hers], person("amina@one.example", "another"))).toEqual([]);
    expect(belongsTo([hers], null)).toEqual([]);
  });
});
