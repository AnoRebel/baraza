import {
  afterFailure,
  afterSending,
  afterUnsending,
  asLeft,
  belongsTo,
  onItsWay,
  readFailure,
  retried,
  sendOrder,
  stillWaiting,
  whatBecame,
  type Queued,
} from "#layers/ui/app/lib/outbox";

/*
 * outboxKey holds the queue across a restart.
 *
 * A message composed on a train and then closed is still a message somebody
 * wrote. Losing it because the tab was closed would defeat the point of
 * queueing it at all.
 */
export const outboxKey = "baraza.outbox";

/**
 * Messages waiting for a server that could not be reached, and those it refused.
 *
 * Shared across the application rather than per component: the queue is a
 * property of the session, and a message composed in one conversation must not
 * vanish because somebody navigated to another.
 */
export function useOutbox() {
  const queue = useState<Queued[]>("outbox", () => []);
  const { user } = useAuth();
  /** The signed-in person's part of the queue: the rest waits for them. */
  const mine = () => belongsTo(queue.value, user.value?.address);

  /** Reads what was left behind by an earlier visit. */
  function restore() {
    if (import.meta.server) return;

    try {
      const stored = localStorage.getItem(outboxKey);
      if (!stored) return;

      const parsed: unknown = JSON.parse(stored);
      if (Array.isArray(parsed)) queue.value = asLeft(parsed as Queued[]);
    } catch {
      /*
       * Unreadable, so discarded. localStorage throws in a private window in
       * some browsers, and a queue that cannot be parsed is one written by a
       * version that shaped it differently — neither is worth a blank page.
       */
      queue.value = [];
    }
  }

  function persist() {
    if (import.meta.server) return;

    try {
      localStorage.setItem(outboxKey, JSON.stringify(queue.value));
    } catch {
      // Full, or refused. The queue still works for this session; it simply
      // will not survive a restart, which is better than failing to send.
    }
  }

  /**
   * Keeps a message that could not be sent, to go by itself later or to be shown
   * as not sent: see whatBecame.
   */
  function keep(message: Omit<Queued, "composedAt" | "state" | "status">, cause: unknown) {
    const kept = { author: user.value?.address, ...message, composedAt: Date.now() };
    queue.value = afterFailure([...queue.value, kept], message.clientToken, cause);
    persist();
  }

  /** Records that a queued message was sent. */
  function sent(clientToken: string) {
    queue.value = afterSending(queue.value, clientToken);
    persist();
  }

  /**
   * Withdraws a message that has not gone yet.
   *
   * Only ever a message still in this queue: once something has reached the
   * server it is a sent message, and taking it back is a deletion the server
   * has to be told about — a different act, with a different record.
   */
  function unsend(clientToken: string) {
    queue.value = afterUnsending(queue.value, clientToken);
    persist();
  }

  /** Lets one that did not go be sent again, with the token it had. */
  function again(clientToken: string, remote: boolean) {
    queue.value = retried(queue.value, clientToken, remote);
    persist();
  }

  /** What one conversation is holding, waiting or refused, oldest first. */
  function waitingIn(roomId: string): Queued[] {
    return sendOrder(mine().filter((message) => message.roomId === roomId));
  }

  /**
   * Sends everything that is waiting, oldest first.
   *
   * Sequential rather than parallel, deliberately: these are somebody's own
   * sentences, and firing them at once would let them arrive in whatever order
   * the network settled on.
   */
  async function flush(send: (message: Queued) => Promise<void>) {
    // One window at a time: another has the same queue, and may see at the same
    // moment that the server is back.
    if (!navigator.locks) return sendAll(send);
    await navigator.locks.request(outboxKey, () => sendAll(send));
  }

  async function sendAll(send: (message: Queued) => Promise<void>) {
    for (const message of sendOrder(mine())) {
      const { clientToken, remote } = message;
      /*
       * Asked again, immediately before sending.
       *
       * The list above was read once, and somebody may have withdrawn this
       * message while an earlier one was in flight, or somebody else have
       * signed in. Without this, unsend works only while nothing is happening —
       * which is exactly when nobody needs it.
       */
      if (!stillWaiting(mine(), clientToken)) continue;

      // Written down first: closed in the middle, it may have arrived.
      if (remote) {
        queue.value = onItsWay(queue.value, clientToken);
        persist();
      }

      try {
        await send(message);
        sent(clientToken);
      } catch (cause) {
        queue.value = afterFailure(queue.value, clientToken, cause);
        persist();

        /*
         * Stops at the first that has to wait, or found nobody there: the rest
         * would meet the same, and go in the order they were written once it is
         * over. One that was refused holds up nothing.
         */
        if (whatBecame(cause, remote) === "waiting" || readFailure(cause) === "unreachable") return;
      }
    }
  }

  return { queue, restore, keep, sent, unsend, again, waitingIn, flush };
}
