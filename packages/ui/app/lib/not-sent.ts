import type { Queued } from "./outbox";

/** The server's own limit, in bytes, which it does not tell. */
const longest = 8000;

/**
 * Why a message was not sent, as one of our sentences, or nothing where it is
 * not known. Never in the server's words, which are for programs.
 */
export function whyNotSent(
  {
    state,
    status,
    body,
    attachmentIds,
  }: Pick<Queued, "state" | "status" | "body" | "attachmentIds">,
  room: { archived?: boolean } | null | undefined,
) {
  if (state === "unsure") return "notification.actions.checkConversation";
  if (status === 412) return "room.why.somebodyElse";
  if (status === 422) return "room.why.words";
  if ((status === 400 || status === 413) && new TextEncoder().encode(body).length > longest) {
    return "room.why.tooLong";
  }
  // 404 is a conversation that is gone, or one of the files.
  const withFiles = attachmentIds.length > 0;
  if (status === 404 && withFiles && room) {
    return body.trim() ? "room.why.fileGone" : "room.why.onlyFileGone";
  }

  if (room?.archived || status === 403 || (status === 404 && !withFiles)) {
    return "notification.actions.cannotWriteHere";
  }
}
