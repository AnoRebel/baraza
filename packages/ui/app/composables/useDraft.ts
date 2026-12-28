import { shallowRef } from "vue";

import { draftsAt, draftsKey, dropped, storeDrafts } from "#layers/ui/app/lib/drafts-key";

// The message box that text was added to from outside, which may be on the page
// already. Heard of at once: the next may be for another box.
const added = shallowRef({ key: "" });

/*
 * What words that may have been sent once were sent under, while nobody changes
 * them: the server then takes sending them again for the same message.
 */
const tokens = new Map<string, { text: string; token: string }>();

/*
 * How to read each message box on the page. Another window may have stored
 * something else for the same conversation, which is not what is seen here.
 */
const boxes = new Map<string, () => string>();

/*
 * Drafts are kept apart from the outbox on purpose: a queued message is
 * something somebody finished and meant to send, and a draft is something they
 * are still writing. Losing the first is a broken promise; losing the second
 * is merely rude, and they deserve different treatment on failure.
 */

/**
 * Text somebody has typed and not yet sent.
 *
 * Kept across reloads so that an update, a crash, or a closed tab does not
 * throw away a half-written message. The application asks people to reload for
 * a new version, and asking that of somebody mid-sentence is only reasonable
 * if the sentence survives it.
 */
export function useDrafts() {
  const { user } = useAuth();
  /** Where this person's are. Nobody's are kept while nobody is signed in. */
  const place = () => (user.value ? draftsKey(user.value.address) : null);

  function all(at: string | null): Record<string, string> {
    if (import.meta.server || !at) return {};
    return draftsAt(at);
  }

  /** What was being written in one conversation. */
  function of(roomId: string, at = place()): string {
    return all(at)[roomId] ?? "";
  }

  /**
   * Records what is being written, or forgets it once it is empty. Says whether
   * it will still be there after a reload.
   */
  function keep(roomId: string, text: string, at = place()): boolean {
    if (import.meta.server || !at) return false;

    if (tokens.get(at + roomId)?.text !== text) tokens.delete(at + roomId);
    const drafts = { ...all(at) };

    /*
     * An empty draft is removed rather than stored as "".
     *
     * Otherwise every conversation somebody has ever opened accumulates an
     * entry, and the store grows without ever holding anything.
     */
    if (text.trim()) drafts[roomId] = text;
    else delete drafts[roomId];

    return storeDrafts(at, drafts);
  }

  /**
   * Adds text that was written somewhere else, such as a reply in a
   * notification that could not be sent: on a new line, after anything already
   * being written. The token is the one it was sent under. Says what keep does.
   */
  function add(key: string, text: string, token?: string): boolean {
    const before = boxes.get(key)?.() || of(key);
    const stored = keep(key, before ? `${before}\n${text}` : text);
    if (token && !before) tokens.set(place() + key, { text, token });
    added.value = { key };
    return stored;
  }

  /** What the words in a message box were sent under before, if they were. */
  const tokenOf = (key: string) => tokens.get(place() + key)?.token;

  /**
   * Holds words that have left a message box to be sent, and returns how to put
   * them back: before anything written there since, and for whoever wrote them,
   * who may no longer be the person here.
   */
  function take(key: string, text: string, token?: string) {
    const at = place();
    if (!at) return () => {};
    const before = dropped.length;
    return () => {
      // They signed out since, which leaves nothing behind. A session that
      // ended by itself is another matter.
      if (dropped.slice(before).includes(at)) return;
      // Somebody else's message box shows nothing of it.
      const here = at === place();
      const since = (here && boxes.get(key)?.()) || of(key, at);
      keep(key, since ? `${text}\n${since}` : text, at);
      if (token && !since) tokens.set(at + key, { text, token });
      if (here) added.value = { key };
    };
  }

  return { of, keep, add, added, tokenOf, take, boxes };
}
