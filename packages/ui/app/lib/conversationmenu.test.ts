import type { Room } from "@baraza/types";
import { describe, expect, it, vi } from "vitest";

import { headerMenuItems } from "./conversationmenu";

/* Which conversations have a code in their menu, and what it is called. */

const channel = {
  kind: "channel",
  visibility: "public",
  member: true,
  archived: false,
  mayInvite: false,
} as Room;
const here = { address: "chat.example.org", invitations: true };
const offered = (room: Partial<Room>, baraza: Partial<typeof here> = {}) =>
  headerMenuItems((key) => key, {
    code: { room: { ...channel, ...room }, ...here, ...baraza, show: vi.fn() },
  }).map((item) => item.label);

const invited = { visibility: "private", mayInvite: true } as const;

describe("a channel's code in its menu", () => {
  it("is there for any member of a public channel", () => {
    expect(offered({})).toEqual(["code.show"]);
    expect(offered({}, { invitations: false })).toEqual(["code.show"]);
    expect(offered({ kind: "disposable" })).toEqual(["code.show"]);
  });

  it("is an invitation to a private one, for whoever may invite", () => {
    expect(offered(invited)).toEqual(["invitation.withCode"]);
    expect(offered({ ...invited, mayInvite: false })).toEqual([]);
    expect(offered({ ...invited, mayInvite: undefined })).toEqual([]);
    expect(offered(invited, { invitations: false })).toEqual([]);
  });

  it.each<[string, Partial<Room>]>([
    ["a direct conversation", { kind: "direct", visibility: "private" }],
    ["an event's conversation", { kind: "event" as Room["kind"], visibility: "private" }],
    ["a channel hosted elsewhere", { homeServer: "other.example" }],
    ["an archived channel", { archived: true }],
    ["a channel not joined", { member: false }],
  ])("is not there for %s", (_, room) => {
    expect(offered(room)).toEqual([]);
    expect(offered({ ...room, mayInvite: true })).toEqual([]);
    expect(offered({ ...invited, ...room })).toEqual([]);
  });

  it("is not there where the baraza has no address", () => {
    expect(offered({}, { address: "" })).toEqual([]);
    expect(offered(invited, { address: undefined })).toEqual([]);
  });
});
