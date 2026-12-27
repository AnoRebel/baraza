// @vitest-environment jsdom
import type { Message, Room } from "@baraza/types";
import { beforeEach, describe, expect, it } from "vitest";

import { foldMessages } from "#layers/ui/app/lib/timeline";
import { useLastSeen } from "./useLastSeen";

const now = Date.now();
const at = (ms: number) => new Date(now + ms).toISOString();

function event(id: string, content: object, more: Partial<Message> = {}): Message {
  return {
    id,
    type: "message.sent",
    sender: "amina@baraza.example",
    sequence: Number(id.slice(1)),
    content,
    sentAt: at(-60_000),
    redacted: false,
    ...more,
  };
}

const stored = () => localStorage.getItem("baraza.lastseen") ?? "";
const shown = () => foldMessages(useLastSeen().of("room")!.messages);

beforeEach(() => localStorage.clear());

describe("what is kept to read with no connection", () => {
  it("loses the words of a message that is deleted, and keeps its place", () => {
    const seen = useLastSeen();
    seen.keep("room", [
      event("$1", { body: "secret one" }, { attachments: [{ id: "a" }] } as Partial<Message>),
      event("$2", { body: "still here" }),
      event("$3", { body: "secret two", replaces: "$1" }, { type: "message.edited" }),
    ]);

    seen.discard("$1");

    expect(stored()).not.toContain("secret");
    expect(shown()).toMatchObject([
      { id: "$1", removed: true, body: "", attachments: [] },
      { id: "$2", removed: false, body: "still here" },
    ]);
  });

  it("loses the words of a message whose time has run out", () => {
    const seen = useLastSeen();
    const lifetime = (ms: number) => ({ kind: "after_sending", expiresAt: at(ms) }) as const;
    seen.keep("room", [
      event("$1", { body: "gone by now" }, { lifetime: lifetime(-1000) }),
      event("$2", { body: "not yet" }, { lifetime: lifetime(60_000) }),
    ]);

    expect(shown().map(({ removed, body }) => ({ removed, body }))).toEqual([
      { removed: true, body: "" },
      { removed: false, body: "not yet" },
    ]);
    // And off the device, the next time anything is written there.
    seen.keep("another", []);
    expect(stored()).not.toContain("gone by now");
  });

  it("goes by how long the conversation keeps its messages as well", () => {
    useLastSeen().keep(
      "room",
      [event("$1", { body: "a minute old" }), event("$2", { body: "new" }, { sentAt: at(0) })],
      { id: "room", retentionSeconds: 30 } as Room,
    );
    expect(shown().map(({ removed }) => removed)).toEqual([true, false]);
  });
});
