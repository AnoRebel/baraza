import { isApiError } from "@baraza/types";
import { createGlobalState, useEventListener, useTimeoutFn } from "@vueuse/core";

/** How many messages the server takes at once. */
const mostAtOnce = 500;
/** How long reports are gathered for, and how long until one that failed goes again. */
const gathering = 1000;
const again = 10_000;

/**
 * Tells the server which messages have been on the reader's screen.
 *
 * Gathered for a moment and sent together. One for the whole application, so
 * that a message shown both in its channel and in its thread is told once, and
 * so that what could not be sent goes later, wherever the reader is by then.
 */
export const useSeen = createGlobalState(() => {
  const rooms = useRooms();
  const { user } = useAuth();

  /** Since the conversation was opened, sent or not. */
  const told = new Set<string>();
  /** Not sent yet, by conversation. */
  const waiting = new Map<string, Set<string>>();

  let delay = gathering;
  const timer = useTimeoutFn(send, () => delay, { immediate: false });

  function wait(roomId: string, ids: string[]) {
    waiting.set(roomId, new Set([...(waiting.get(roomId) ?? []), ...ids]));
    if (!timer.isPending.value) timer.start();
    delay = gathering;
  }

  function add(roomId: string, id: string) {
    told.add(id);
    wait(roomId, [id]);
  }

  function send() {
    timer.stop();
    const reports = [...waiting];
    waiting.clear();
    for (const [roomId, ids] of reports) {
      const all = [...ids];
      while (all.length) void report(roomId, all.splice(0, mostAtOnce));
    }
  }

  async function report(roomId: string, ids: string[]) {
    const reader = user.value?.id;
    try {
      await rooms.markSeen(roomId, ids);
    } catch (cause) {
      // The answer would be the same again, or is no longer this reader's.
      const refused =
        isApiError(cause) && ["forbidden", "not-found", "invalid"].includes(cause.code);
      if (refused || user.value?.id !== reader) return;
      delay = again;
      wait(roomId, ids);
    }
  }

  // The last that is heard of a page that is closed.
  useEventListener(document, "visibilitychange", () => document.hidden && send());

  // What somebody saw is theirs, and not for whoever signs in next to report.
  watch(
    () => user.value?.id,
    () => {
      told.clear();
      waiting.clear();
    },
    { flush: "sync" },
  );

  return {
    /** Notes that a message has been on the screen. */
    add,
    has: (id: string) => told.has(id),
    /** Sends what is waiting, without waiting for more. */
    send,
    /** Begins a conversation, in which each message is told once. */
    open() {
      told.clear();
      send();
    },
  };
});
