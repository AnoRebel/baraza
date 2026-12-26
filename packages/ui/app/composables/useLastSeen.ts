import type { Message, Room } from "@baraza/types";
import {
  remember as rememberIn,
  type Remembered,
  withoutExpired,
  withoutGone,
} from "#layers/ui/app/lib/lastseen";
import {
  readLastSeen,
  rewriteLastSeen,
  type Store,
  storageKey,
} from "#layers/ui/app/lib/lastseen-store";

/**
 * What each conversation looked like when the server was last reached.
 *
 * Read when a timeline cannot be fetched, so that opening the application on a
 * train shows the conversation rather than an empty room. What is shown is
 * labelled as last known rather than presented as current: a stale timeline
 * passed off as live would have somebody replying to a conversation that has
 * moved on.
 */
export function useLastSeen() {
  /** Everything kept, without what a message whose time has run out since said. */
  function all(): Store {
    try {
      const store = readLastSeen();
      for (const kept of Object.values(store)) {
        kept.messages = withoutExpired(kept.messages, kept.room, Date.now());
      }
      return store;
    } catch {
      // Written by a version that shaped it differently.
      return {};
    }
  }

  /** What was last seen in one conversation, if anything. */
  function of(roomId: string): Remembered<Message, Room> | null {
    return all()[roomId] ?? null;
  }

  /** Records what a conversation looks like now. */
  function keep(roomId: string, messages: Message[], room?: Room) {
    if (import.meta.server) return;

    try {
      localStorage.setItem(
        storageKey,
        JSON.stringify(rememberIn(all(), roomId, messages, Date.now(), room)),
      );
    } catch {
      // Full, or refused. The application still works; it simply will not have
      // anything to show the next time it opens without a connection.
    }
  }

  /** Takes out what a message said, once it has been deleted. */
  function discard(messageId: string) {
    rewriteLastSeen((messages) => withoutGone(messages, ({ id }) => id === messageId));
  }

  return { of, keep, discard };
}
