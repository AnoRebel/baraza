import type { Message, Room } from "@baraza/types";
import {
  remember as rememberIn,
  type Remembered,
  withoutExpired,
  withoutGone,
} from "#layers/ui/app/lib/lastseen";

type Store = Record<string, Remembered<Message, Room>>;

/*
 * storageKey holds conversations across a restart.
 *
 * The point of keeping them at all is the visit that starts with no
 * connection, and that visit is usually a fresh page load.
 */
const storageKey = "baraza.lastseen";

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
    if (import.meta.server) return {};

    try {
      const stored = localStorage.getItem(storageKey);
      if (!stored) return {};

      const parsed: unknown = JSON.parse(stored);
      if (typeof parsed !== "object" || parsed === null) return {};
      const store = parsed as Store;
      for (const kept of Object.values(store)) {
        kept.messages = withoutExpired(kept.messages, kept.room, Date.now());
      }
      return store;
    } catch {
      // Unreadable or written by a version that shaped it differently.
      // Nothing here is worth failing over: it is a convenience, not a record.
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

  /** Changes messages wherever they are kept, leaving when each was last seen. */
  function amend(change: (message: Message) => Message) {
    rewrite((messages) => messages.map(change));
  }

  /** Takes out what a message said, once it has been deleted. */
  function discard(messageId: string) {
    rewrite((messages) => withoutGone(messages, ({ id }) => id === messageId));
  }

  function rewrite(change: (messages: Message[]) => Message[]) {
    if (import.meta.server) return;

    try {
      const store = all();
      for (const kept of Object.values(store)) kept.messages = change(kept.messages);
      localStorage.setItem(storageKey, JSON.stringify(store));
    } catch {
      // As in keep: what is stored goes on being what it was.
    }
  }

  /** Forgets everything, for signing out. */
  function forget() {
    if (import.meta.server) return;

    try {
      localStorage.removeItem(storageKey);
      // The sidebar's list too: it is the same person's conversations, kept
      // under its own key because the layout writes it.
      localStorage.removeItem("baraza.lastseen.rooms");
      // Drafts too: what somebody was writing is theirs, and the next person
      // at this browser is not them.
      localStorage.removeItem("baraza.drafts");
    } catch {
      // Nothing to do. The next sign-in overwrites it anyway.
    }
  }

  return { of, keep, amend, discard, forget };
}
