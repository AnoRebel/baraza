/**
 * Messages composed while the server could not be reached.
 *
 * The rule this exists for: somebody typing on a bus should not lose what they
 * wrote, and should not be told it was sent when it was not. Both halves
 * matter — a message that silently vanishes and a message that silently
 * pretends are the same betrayal in opposite directions.
 */

import type { Attachment } from "@baraza/types";
import { readFailure, type Failure } from "./reachability";

// Re-exported so that callers thinking of this as an outbox concern find it
// here, while the rule itself lives where three other modules can reach it.
export { readFailure, type Failure };

/** A message waiting to be sent. */
export interface Queued {
  /** Doubles as the idempotency token, so a retry cannot post twice. */
  clientToken: string;
  roomId: string;
  body: string;
  attachmentIds: string[];
  /** What the files are, for bringing them back to the message box. */
  files?: Attachment[];
  /** When it was composed, so the timeline can order it against what arrived. */
  composedAt: number;
  /**
   * What became of it, where it does not simply wait to be sent: the server
   * said no, nobody can say whether it arrived, or it is on its way to another
   * baraza. None of these is sent by itself.
   */
  state?: "refused" | "unsure" | "sending";
  /** Being sent at this moment, by whichever window: it may arrive yet. */
  trying?: true;
  /** What the server answered when it said no, for saying why. */
  status?: number;
  /** For a conversation another baraza hosts, which knows no second try by its token. */
  remote?: boolean;
  /**
   * Who wrote it, as user@server. A room's identifier means nothing on
   * another server, and a message is its author's to send, so a queue held
   * across a change of server or account sends each message only as the person
   * on the server it was written for. Absent on messages queued before this
   * was recorded, which go as they always did.
   */
  author?: string;
  /**
   * The identifier of their account, which stays theirs where an address may
   * come to be another person's. Absent on messages queued before it was kept.
   */
  account?: string;
}

/** What in the queue is the given person's to send: by their account, or else by their address. */
export function belongsTo(
  queue: Queued[],
  person: { id: string; address: string } | null | undefined,
): Queued[] {
  return queue.filter(({ account, author }) =>
    account ? account === person?.id : !author || author === person?.address,
  );
}

/**
 * What a server answers whoever is asking, whatever it is about: sign in, this
 * is somebody else, not so fast.
 */
const aboutWhoAsks = [401, 412, 429];

const statusOf = (cause: unknown) => (cause as { status?: unknown } | null)?.status;

/**
 * What became of a message that could not be sent.
 *
 * It waits where nobody has said no: the server was not reached, failed, or
 * asked for time, or its writer is not the one signed in. Not where another baraza
 * hosts the conversation, once it may have arrived there: a second try could
 * post it twice. This server answers 409 there both when that one refused and
 * when it was not heard from in time. Nor where a server said "see other": it
 * took the message, or may have.
 */
export function whatBecame(cause: unknown, remote = false): "waiting" | "refused" | "unsure" {
  const status = statusOf(cause);
  if (aboutWhoAsks.includes(status as number)) return "waiting";
  if (status === 303) return "unsure";
  const unreachable = readFailure(cause) === "unreachable";
  if (remote) return unreachable || status === 409 ? "unsure" : "refused";
  return unreachable ? "waiting" : "refused";
}

/**
 * How much of what waits would meet the same as a message that did not go.
 *
 * All of it where nobody answered, or the answer was about who is asking. The
 * rest of its conversation where the server had trouble with this one: they go
 * in the order they were written, and the others need not wait for that.
 */
export function holdsUp(cause: unknown): "everything" | "conversation" | "nothing" {
  const status = statusOf(cause);
  if (!status || aboutWhoAsks.includes(status as number)) return "everything";
  return readFailure(cause) === "unreachable" ? "conversation" : "nothing";
}

/**
 * The queue with one message changed.
 *
 * Returns a new array rather than mutating, so a caller holding the old one
 * for a render is not changed underneath it.
 */
function changed(queue: Queued[], clientToken: string, change: Partial<Queued>): Queued[] {
  return queue.map((message) =>
    message.clientToken === clientToken ? { ...message, ...change } : message,
  );
}

/** The queue after a message failed to send. It is kept, whatever the failure. */
export function afterFailure(queue: Queued[], clientToken: string, cause: unknown): Queued[] {
  const remote = queue.find((message) => message.clientToken === clientToken)?.remote;
  const became = whatBecame(cause, remote);
  return changed(queue, clientToken, {
    state: became === "waiting" ? undefined : became,
    status: became === "refused" ? (cause as { status: number }).status : undefined,
    trying: undefined,
  });
}

/**
 * The queue once somebody asked for one that did not go to be sent again. Where
 * nobody knows now who hosts its conversation, it goes the way it was to go.
 */
export function retried(queue: Queued[], clientToken: string, remote?: boolean): Queued[] {
  const way = remote === undefined ? {} : { remote };
  return changed(queue, clientToken, { state: undefined, status: undefined, ...way });
}

/**
 * The queue while one is being sent. Only one to another baraza is shown as
 * something other than waiting: this server knows a second try.
 */
export function onItsWay(queue: Queued[], clientToken: string): Queued[] {
  return queue.map((message) => {
    if (message.clientToken !== clientToken) return message;
    return message.remote ? { ...message, state: "sending" } : { ...message, trying: true };
  });
}

/**
 * A queue as it was left behind. What was on its way to another baraza may have
 * arrived.
 */
export function asLeft(queue: Queued[]): Queued[] {
  return queue.map(({ trying: _, ...message }) =>
    message.state === "sending" ? { ...message, state: "unsure" } : message,
  );
}

/**
 * The queue after a message was sent.
 *
 * Removed by token rather than by position: the queue may have been added to
 * while the request was in flight, and removing an index would drop whatever
 * happened to be sitting there.
 */
export function afterSending(queue: Queued[], clientToken: string): Queued[] {
  return queue.filter((message) => message.clientToken !== clientToken);
}

/**
 * The queue after somebody withdrew a message.
 *
 * The same removal as a successful send, kept separate because the two are
 * different intentions that happen to share a mechanism. Naming it after what
 * somebody did means a later change to one cannot silently alter the other.
 */
export function afterUnsending(queue: Queued[], clientToken: string): Queued[] {
  return queue.filter((message) => message.clientToken !== clientToken);
}

/**
 * Whether a message is still waiting to be sent, and has not been refused.
 *
 * Asked immediately before sending, because a queue read at the start of a
 * flush is a queue that may since have had something withdrawn from it. A
 * message somebody unsent while the one before it was in flight must not go.
 */
export function stillWaiting(queue: Queued[], clientToken: string): boolean {
  return queue.some((message) => message.clientToken === clientToken && !message.state);
}

/**
 * The order in which a queue is sent.
 *
 * Oldest first, so a conversation arrives in the order it was written. Sending
 * newest first would reorder somebody's own sentences, which reads as
 * incoherence rather than as a delay.
 */
export function sendOrder(queue: Queued[]): Queued[] {
  return [...queue].sort((a, b) => a.composedAt - b.composedAt);
}
