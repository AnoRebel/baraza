import type { Message, Room } from "@baraza/types";
import type { Remembered } from "./lastseen";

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
  if (import.meta.server) return {};

  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    return typeof parsed === "object" && parsed !== null ? (parsed as Store) : {};
  } catch {
    // Unreadable or written by a version that shaped it differently.
    // Nothing here is worth failing over: it is a convenience, not a record.
    return {};
  }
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
