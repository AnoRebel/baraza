import { watch, type Ref } from "vue";

import {
  afterFailure,
  afterSending,
  afterUnsending,
  asLeft,
  belongsTo,
  holdsUp,
  onItsWay,
  retried,
  sendOrder,
  stillWaiting,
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

export const useOutboxQueue = () => useState<Queued[]>("outbox", () => []);

/** Whether the queue could not be written down, so that this window's is the one there is. */
let unwritten = false;

/** The queue as it is kept, which another window may have changed. */
function kept(otherwise: Queued[]): Queued[] {
  if (unwritten) return otherwise;
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(outboxKey) ?? "null");
    if (Array.isArray(parsed)) return parsed;
  } catch {
    // Refused, as in some private windows, or not a queue at all. Neither is
    // worth a blank page.
  }
  return otherwise;
}

function write(queue: Queued[]) {
  try {
    localStorage.setItem(outboxKey, JSON.stringify(queue));
    unwritten = false;
  } catch {
    // Full, or refused. The queue still works for this session; it simply
    // will not survive a restart, which is better than failing to send.
    unwritten = true;
  }
}

/**
 * Gives one person's messages to them under a new username. Where they are kept
 * and in memory, as neither may have been read into the other yet.
 */
export function moveOutbox(queue: Ref<Queued[]>, from: string, to: string) {
  const moved = (all: Queued[]) =>
    all.map((message) => (message.author === from ? { ...message, author: to } : message));
  const before = kept([]);
  queue.value = moved(queue.value);
  if (before.length) write(moved(before));
}

/**
 * Messages waiting for a server that could not be reached, and those it refused.
 *
 * Shared across the application rather than per component: the queue is a
 * property of the session, and a message composed in one conversation must not
 * vanish because somebody navigated to another. What sends it is
 * useOutboxSending.
 */
export function useOutbox() {
  const queue = useOutboxQueue();
  const { user } = useAuth();
  /** The signed-in person's part of the queue: the rest waits for them. */
  const mine = () => belongsTo(queue.value, user.value);

  /** Whether anything of theirs is to be sent as soon as it can be. */
  const waits = computed(() => Boolean(user.value) && mine().some(({ state }) => !state));

  /** Changes the queue as it is now, whichever window changed it last. */
  function change(next: (queue: Queued[]) => Queued[]) {
    if (import.meta.server) return;
    queue.value = next(kept(queue.value));
    write(queue.value);
  }

  /** Takes over what another window has done to the queue. */
  function refresh() {
    queue.value = kept(queue.value);
  }

  /** Reads what was left behind by an earlier visit. */
  function restore() {
    if (import.meta.server) return;
    refresh();
    void alone(() => change(asLeft));
  }

  /**
   * One window at a time: another has the same queue, and may see at the same
   * moment that the server is back. Only here is it known that no other window
   * has a message on its way.
   *
   * Without locks, which a browser has only over HTTPS, two windows may send the
   * same message at once. A server knows it by its token; another baraza does
   * not, and there two windows could still post it twice if both began within
   * the moment one takes to tell the other.
   *
   * With locks, too, a message for a conversation hosted elsewhere can now and
   * then be shown as one that may not have been sent, when it was: a window hears
   * a little later what another has done, and may find it still on its way there.
   */
  async function alone<T>(work: () => T | Promise<T>): Promise<T> {
    if (!navigator.locks) return work();
    return (await navigator.locks.request(outboxKey, work)) as T;
  }

  /**
   * Keeps a message, to go by itself or to be shown as not sent: see whatBecame.
   * The cause is why it did not go, for one that was tried.
   */
  function keep(message: Omit<Queued, "composedAt" | "state" | "status">, cause?: unknown) {
    const { address: author, id: account } = user.value ?? {};
    const writer = message.author ? {} : { author, account };
    const added = { ...writer, ...message, composedAt: Date.now() };
    change((queue) => {
      const now = [...queue, added];
      return cause === undefined ? now : afterFailure(now, message.clientToken, cause);
    });
  }

  /**
   * Withdraws a message that has not gone yet.
   *
   * Only ever a message still in this queue: once something has reached the
   * server it is a sent message, and taking it back is a deletion the server
   * has to be told about — a different act, with a different record.
   */
  function unsend(clientToken: string) {
    change((queue) => afterUnsending(queue, clientToken));
  }

  /**
   * Waits until a message is not being sent, and says whether it is still here:
   * one that went is not.
   */
  async function settled(clientToken: string): Promise<boolean> {
    const now = () => queue.value.find((message) => message.clientToken === clientToken);
    while (now()?.trying) {
      await new Promise<void>((resolve) => {
        watch(queue, () => resolve(), { once: true });
      });
    }
    return Boolean(now());
  }

  /** Lets one that did not go be sent again, with the token it had. */
  function again(clientToken: string, remote?: boolean) {
    change((queue) => retried(queue, clientToken, remote));
  }

  /** What one conversation is holding, waiting or refused, oldest first. */
  function waitingIn(roomId: string): Queued[] {
    return sendOrder(mine().filter((message) => message.roomId === roomId));
  }

  /**
   * Sends everything that is waiting, oldest first, and says whether any went.
   *
   * Sequential rather than parallel, deliberately: these are somebody's own
   * sentences, and firing them at once would let them arrive in whatever order
   * the network settled on.
   */
  const flush = (send: (message: Queued) => Promise<void>) => alone(() => sendAll(send));

  async function sendAll(send: (message: Queued) => Promise<void>) {
    // Whatever is on its way now was left so by a window that has gone.
    if (navigator.locks) change(asLeft);

    let went = false;
    const heldUp = new Set<string>();
    for (const { clientToken, roomId } of sendOrder(mine())) {
      /*
       * Asked again, immediately before sending.
       *
       * The list above was read once, and somebody may have withdrawn this
       * message while an earlier one was in flight, or somebody else have
       * signed in. Without this, unsend works only while nothing is happening —
       * which is exactly when nobody needs it.
       */
      refresh();
      if (heldUp.has(roomId) || !stillWaiting(mine(), clientToken)) continue;
      const message = queue.value.find((message) => message.clientToken === clientToken)!;

      // Written down first: closed in the middle, it may have arrived.
      change((queue) => onItsWay(queue, clientToken));

      try {
        await send(message);
        change((queue) => afterSending(queue, clientToken));
        went = true;
      } catch (cause) {
        change((queue) => afterFailure(queue, clientToken, cause));
        const holds = holdsUp(cause);
        if (holds === "everything") break;
        if (holds === "conversation") heldUp.add(roomId);
      }
    }
    return went;
  }

  return { queue, waits, restore, refresh, keep, unsend, settled, again, waitingIn, flush };
}
