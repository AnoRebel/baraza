import type { Message, MessagePage } from "@baraza/types";
import { isApiError } from "@baraza/types";
import { isOwnAddress } from "#layers/ui/app/lib/names";

/*
 * Edits, updated controls and deletions are events of their own, which come
 * later than the message they change. They are applied wherever the reader is,
 * and are never a place to read on from: an edit made today sits at the end of
 * the conversation however old the message is.
 */
const CHANGES = new Set(["message.edited", "message.updated", "message.deleted"]);
const isChange = (event: Message) => CHANGES.has(event.type);

/** Lists put together in order, each event once; a later list's copy is kept. */
function merge(...lists: Message[][]): Message[] {
  const byId = new Map(lists.flat().map((event) => [event.id, event]));
  return [...byId.values()].sort((a, b) => a.sequence - b.sequence);
}

/**
 * The part of a conversation that is loaded, read a page at a time.
 *
 * What is loaded never has a hole in it. While it stops short of the latest
 * message, whatever arrives is held back and counted rather than added below
 * a gap, and joins the list when the reader gets there.
 */
export function useTimeline(roomId: Ref<string>) {
  const rooms = useRooms();
  const { user } = useAuth();
  const shownLive = useShownLive();

  const events = ref<Message[]>([]);
  const hasOlder = ref(false);
  const hasNewer = ref(false);
  const loadingMore = ref(false);

  /** What arrived while an old page is shown, oldest first. */
  const held = ref<Message[]>([]);
  /** How many of those are messages. The reader's own are no news to them. */
  const waiting = computed(
    () =>
      held.value.filter(
        (event) => event.type === "message.sent" && !isOwnAddress(user.value, event.sender),
      ).length,
  );

  // The last position known in this conversation, on screen or not.
  let position = 0;

  /*
   * Counts each time what was asked for stops being wanted, so that a late
   * answer is dropped: it belongs to another place in the conversation, or to
   * another conversation.
   */
  let wanted = 0;
  // Counts each time the list has been replaced by another.
  let lists = 0;

  /**
   * Drops whatever has been asked for and not answered. Nothing is lost by it:
   * what arrives goes into the list, or is held, as it comes.
   */
  function cancel() {
    wanted += 1;
    loadingMore.value = false;
  }

  watch(
    roomId,
    () => {
      cancel();
      lists += 1;
      events.value = [];
      held.value = [];
      hasOlder.value = false;
      hasNewer.value = false;
      position = 0;
    },
    // At once, so nothing of the last conversation is taken for this one's.
    { flush: "sync" },
  );

  /** Asks for a page to show in place of what is there. */
  async function replace(ask?: { around: string }): Promise<MessagePage> {
    cancel();
    const current = wanted;
    const page = await rooms.messages(roomId.value, ask);
    if (current !== wanted) return page;
    lists += 1;

    const read = [...page.messages, ...page.changes];
    // Arrived after the page was read, so not in it.
    const since = [...events.value, ...held.value].filter((event) => event.sequence > page.latest);

    if (page.hasNewer) {
      held.value = without(
        merge(
          held.value,
          since.filter((event) => !isChange(event)),
        ),
        read,
      );
      events.value = merge(since.filter(isChange), read);
    } else {
      held.value = [];
      events.value = merge(since, read);
    }
    hasOlder.value = page.hasOlder;
    hasNewer.value = page.hasNewer;
    position = Math.max(position, page.latest);
    return page;
  }

  /** Asks for a page to add to what is there; nothing when it is too late to add. */
  async function more(ask: { before: number } | { after: number }) {
    const current = wanted;
    loadingMore.value = true;
    try {
      const page = await rooms.messages(roomId.value, ask);
      return current === wanted ? page : undefined;
    } catch (cause) {
      if (current === wanted) throw cause;
    } finally {
      if (current === wanted) loadingMore.value = false;
    }
  }

  /** The latest page. Answers where live delivery resumes from. */
  async function latest(): Promise<number> {
    return (await replace()).latest;
  }

  /** The page around a message, or false when it is not there to be shown. */
  async function around(eventId: string): Promise<boolean> {
    try {
      await replace({ around: eventId });
      return true;
    } catch (cause) {
      if (isApiError(cause) && cause.code === "not-found") return false;
      throw cause;
    }
  }

  async function older() {
    const first = events.value.find((event) => !isChange(event));
    if (!first || !hasOlder.value || loadingMore.value) return;

    const page = await more({ before: first.sequence });
    if (!page) return;
    events.value = merge(events.value, page.messages, page.changes);
    hasOlder.value = page.hasOlder;
  }

  async function newer() {
    const last = events.value.findLast((event) => !isChange(event));
    if (!last || !hasNewer.value || loadingMore.value) return;

    const page = await more({ after: last.sequence });
    if (!page) return;
    const read = merge(events.value, page.messages, page.changes);
    if (page.hasNewer) {
      events.value = read;
      held.value = without(held.value, read);
    } else {
      // Only what came after the page was read: anything earlier that is not
      // in it has expired or been taken down since.
      events.value = merge(
        held.value.filter((event) => event.sequence > page.latest),
        read,
      );
      held.value = [];
    }
    hasNewer.value = page.hasNewer;
    position = Math.max(position, page.latest);
  }

  /**
   * Takes an event that has just happened. Answers whether it is new and on
   * screen: the sender receives their own twice, and a reconnection may
   * repeat some.
   */
  function receive(event: Message): boolean {
    position = Math.max(position, event.sequence);
    const known = (one: Message) => one.id === event.id;
    if (events.value.some(known) || held.value.some(known)) return false;
    shownLive.arrived(event);

    if (hasNewer.value && !isChange(event)) {
      held.value = [...held.value, event];
      return false;
    }
    events.value = merge(events.value, [event]);
    return true;
  }

  return {
    events,
    hasOlder,
    hasNewer,
    loadingMore,
    waiting,
    latest,
    older,
    newer,
    around,
    receive,
    /**
     * Sends a read mark, with what came live if the list is in front of the
     * reader; see useShownLive.
     */
    reportShown: (inView: () => boolean, moved: boolean, mark: (ids: string[]) => Promise<void>) =>
      shownLive.report(events.value, inView, moved, mark),
    cancel,
    /** Which list this is: another number, another list. */
    list: () => lists,
    /** The last position known, which may be past what is on screen. */
    position: () => position,
  };
}

function without(events: Message[], shown: Message[]): Message[] {
  const ids = new Set(shown.map((event) => event.id));
  return events.filter((event) => !ids.has(event.id));
}
