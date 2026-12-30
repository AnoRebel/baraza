import type { Message, Room } from "@baraza/types";
import type { Remembered } from "./lastseen";
import { forgetStored, readStored } from "./stored";

/*
 * What every page needs of the conversations kept for reading offline: taking
 * something out of them, and forgetting them. Apart from useLastSeen because
 * that loads with a conversation, and this before anything is shown.
 */

export type Store = Record<string, Remembered<Message, Room>>;

/*
 * storageKey holds conversations across a restart.
 *
 * The point of keeping them at all is the visit that starts with no
 * connection, and that visit is usually a fresh page load.
 */
export const storageKey = "baraza.lastseen";

/** Everything kept, as it is stored. */
export function readLastSeen(): Store {
  // Unreadable is nothing: it is a convenience, not a record.
  return import.meta.server ? {} : readStored<Store>(storageKey);
}

/** Changes the messages of every conversation, leaving when each was last seen. */
export function rewriteLastSeen(change: (messages: Message[]) => Message[]) {
  if (import.meta.server) return;

  try {
    const store = readLastSeen();
    for (const kept of Object.values(store)) kept.messages = change(kept.messages);
    localStorage.setItem(storageKey, JSON.stringify(store));
  } catch {
    // What is stored goes on being what it was.
  }
}

/** Changes messages wherever they are kept. */
export function amendLastSeen(change: (message: Message) => Message) {
  rewriteLastSeen((messages) => messages.map(change));
}

/** Forgets everything a person kept, for when they are no longer signed in here. */
export function forgetLastSeen() {
  if (import.meta.server) return;

  // The sidebar's list too: it is the same person's conversations, kept under
  // its own key because the layout writes it.
  forgetStored(storageKey, "baraza.lastseen.rooms");
}
