import { expect, it } from "vitest";

import type { Queued } from "./outbox";
import { whyNotSent } from "./not-sent";

const refused = (status: number, more: Partial<Queued> = {}): Queued => ({
  clientToken: "t",
  roomId: "room",
  body: "Habari",
  attachmentIds: [],
  composedAt: 1,
  state: "refused",
  status,
  ...more,
});
const open = { archived: false };

it("says why a message was not sent, where that is known", () => {
  expect(whyNotSent(refused(400, { body: "é".repeat(4001) }), open)).toBe("room.why.tooLong");
  expect(whyNotSent(refused(413, { body: "a".repeat(9000) }), open)).toBe("room.why.tooLong");
  expect(whyNotSent(refused(422), open)).toBe("room.why.words");
  expect(whyNotSent(refused(412), open)).toBe("room.why.somebodyElse");
  expect(whyNotSent(refused(403), open)).toBe("notification.actions.cannotWriteHere");
  expect(whyNotSent(refused(409), { archived: true })).toBe("notification.actions.cannotWriteHere");
  expect(whyNotSent(refused(404), undefined)).toBe("notification.actions.cannotWriteHere");
  expect(whyNotSent(refused(404, { attachmentIds: ["f"] }), open)).toBe("room.why.fileGone");
  expect(whyNotSent(refused(404, { attachmentIds: ["f"], body: "" }), open)).toBe(
    "room.why.onlyFileGone",
  );
  expect(whyNotSent(refused(409, { state: "unsure" }), open)).toBe(
    "notification.actions.checkConversation",
  );
});

it("says nothing where it is not", () => {
  expect(whyNotSent(refused(400), open)).toBeUndefined();
  expect(whyNotSent(refused(409), open)).toBeUndefined();
  // The conversation, or the file.
  expect(whyNotSent(refused(404, { attachmentIds: ["f"] }), undefined)).toBeUndefined();
});
