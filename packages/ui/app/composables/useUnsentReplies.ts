import type { Ref } from "vue";

/** What somebody typed in a notification that is not known to have arrived. */
export interface UnsentReply {
  /** What the server recognises a second try by. */
  token: string;
  text: string;
  /** "unsure" where it may have arrived all the same. */
  state: string;
}

/**
 * Where the application keeps them until they are back in a message box.
 *
 * Injected, as only what raises the notifications knows. An application that
 * provides none has none to give back.
 */
export interface UnsentReplies {
  /** One person's, in a conversation or one of its threads, oldest first. */
  of: (who: string, roomId: string, threadRoot?: string) => Promise<UnsentReply[]>;
  /** Forgets those that are safe elsewhere, or not wanted. */
  letGo: (tokens: string[]) => Promise<void>;
  /**
   * Runs with no other window taking the same ones, where there can be another.
   * Two showing one conversation would otherwise each put them in its box.
   */
  alone?: (work: () => Promise<void>) => Promise<void>;
  /** A conversation, or one of its threads, has been on the page for a moment. */
  opened?: (roomId: string, threadRoot?: string) => void;
  /** Counts the times there may be more of them. */
  changed: Ref<number>;
}

export const unsentRepliesKey = Symbol("baraza.unsentReplies") as InjectionKey<UnsentReplies>;

export const useUnsentReplies = () => inject(unsentRepliesKey, null);
