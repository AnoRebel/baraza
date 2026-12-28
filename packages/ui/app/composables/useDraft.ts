import { ref } from "vue";

import { draftsKey } from "#layers/ui/app/lib/drafts-key";

// Counts the times text was added from outside a message box, for the one that
// may be on the page already.
const added = ref(0);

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

  function all(): Record<string, string> {
    const at = place();
    if (import.meta.server || !at) return {};

    try {
      const stored = localStorage.getItem(at);
      if (!stored) return {};

      const parsed: unknown = JSON.parse(stored);
      return typeof parsed === "object" && parsed !== null
        ? (parsed as Record<string, string>)
        : {};
    } catch {
      return {};
    }
  }

  /** What was being written in one conversation. */
  function of(roomId: string): string {
    return all()[roomId] ?? "";
  }

  /** Records what is being written, or forgets it once it is empty. */
  function keep(roomId: string, text: string) {
    const at = place();
    if (import.meta.server || !at) return;

    try {
      const drafts = all();

      /*
       * An empty draft is removed rather than stored as "".
       *
       * Otherwise every conversation somebody has ever opened accumulates an
       * entry, and the store grows without ever holding anything.
       */
      if (text.trim()) drafts[roomId] = text;
      else delete drafts[roomId];

      localStorage.setItem(at, JSON.stringify(drafts));
    } catch {
      // Full, or a private window. The draft still works for this session; it
      // simply will not survive a reload.
    }
  }

  /**
   * Adds text that was written somewhere else, such as a reply in a
   * notification that could not be sent: on a new line, after anything already
   * being written.
   */
  function add(key: string, text: string) {
    const before = of(key);
    keep(key, before ? `${before}\n${text}` : text);
    added.value++;
  }

  return { of, keep, add, added };
}
