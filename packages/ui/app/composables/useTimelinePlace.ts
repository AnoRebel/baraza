import {
  promiseTimeout,
  until,
  useEventListener,
  useInfiniteScroll,
  useResizeObserver,
  useScroll,
} from "@vueuse/core";

import type { useTimeline } from "#layers/ui/app/composables/useTimeline";

/**
 * Where the reader is in a conversation, and going somewhere else in it.
 *
 * Scrolling near either end of what is loaded reads the next page there,
 * without moving what is being read.
 */
export function useTimelinePlace(
  /** What scrolls. */
  element: Ref<HTMLElement | null>,
  /** What is in it, watched for growing. */
  content: Ref<HTMLElement | null>,
  timeline: ReturnType<typeof useTimeline>,
  /** While the conversation is opening, when there is nowhere to go in it. */
  loading: Ref<boolean>,
  /** Called when scrolling has added a page. */
  onPage: () => void,
) {
  /*
   * Whether the reader is at the end is as of their last scroll, so a message or a
   * picture that makes the list longer does not count as having scrolled up.
   */
  const { arrivedState, measure } = useScroll(element, { offset: { bottom: 80 } });
  const atLatest = computed(() => arrivedState.bottom && !timeline.hasNewer.value);

  /*
   * Moves to another place in the conversation: opening it, going to a message,
   * returning to the latest. Numbered, so that one overtaken by another does
   * nothing more. Pages are not read on scroll until a move has landed, or the
   * list would be read on from wherever it happened to be on the way.
   */
  let moves = 0;
  const landed = ref(false);

  function start() {
    landed.value = false;
    // A page asked for by the move this overtakes would take the reader away
    // from where this one goes.
    timeline.cancel();
    return ++moves;
  }

  /** A move once the conversation has opened, which nothing but another opening overtakes. */
  async function next() {
    while (loading.value) await until(loading).toBe(false);
    return start();
  }

  function end(move: number) {
    if (move === moves) landed.value = true;
  }

  const distance = 200;
  useInfiniteScroll(element, () => readOn("older"), {
    direction: "top",
    distance,
    canLoadMore: () => landed.value && timeline.hasOlder.value,
  });
  useInfiniteScroll(element, () => readOn("newer"), {
    direction: "bottom",
    distance,
    canLoadMore: () => landed.value && timeline.hasNewer.value,
  });

  /** Adds a page above or below, without moving what is being read. */
  async function readOn(direction: "older" | "newer") {
    try {
      await timeline[direction]();
    } catch {
      // Asked again in a while, for as long as the reader stays here.
      await promiseTimeout(5000);
      return;
    }
    onPage();
    await nextTick();
    keepPlace();
  }

  /*
   * The message being read, and how far down the content it starts.
   *
   * Browsers can keep a reader's place by themselves, but WebKit does not, and
   * the desktop application runs on it on Linux and macOS. So the list tells
   * them all not to (overflow-anchor), and this does it everywhere.
   */
  let anchor: { id: string; at: number; list: number } | undefined;

  const offsetIn = (list: HTMLElement, row: HTMLElement) =>
    row.getBoundingClientRect().top - list.getBoundingClientRect().top + list.scrollTop;

  /**
   * Puts back what is being read when something above it has changed height: a
   * page added, a reaction drawn, a picture or a preview arriving.
   *
   * Goes by how far the message has moved within the content, which scrolling
   * does not change, so somebody scrolling meanwhile is moved by what was
   * added and never against their own scrolling. In another list the same
   * message is somewhere else for another reason, and nothing is put back,
   * unless that list was read to stand in for the last.
   */
  function keepPlace(standingIn = false) {
    const list = element.value;
    if (!list || loading.value) {
      anchor = undefined;
      return;
    }

    if (anchor && (standingIn || anchor.list === timeline.list())) {
      const row = list.querySelector<HTMLElement>(`[id="message-${CSS.escape(anchor.id)}"]`);
      const moved = row ? offsetIn(list, row) - anchor.at : 0;
      if (moved) list.scrollTop += moved;
    }

    const row = firstInView(list);
    anchor = row && {
      id: row.dataset.messageId!,
      at: offsetIn(list, row),
      list: timeline.list(),
    };
  }

  /** The first message that starts in view, or the one that fills it. */
  function firstInView(list: HTMLElement): HTMLElement | undefined {
    const rows = list.querySelectorAll<HTMLElement>("[data-message-id]");
    const view = list.getBoundingClientRect();
    const top = (index: number) => rows[index]!.getBoundingClientRect().top;

    // By halves, since this runs on every scroll and the list may be long.
    let from = 0;
    let to = rows.length - 1;
    while (from < to) {
      const middle = (from + to) >> 1;
      if (top(middle) < view.top) from = middle + 1;
      else to = middle;
    }
    return rows[from > 0 && top(from) >= view.bottom ? from - 1 : from];
  }

  useEventListener(element, "scroll", () => keepPlace(), { passive: true });
  // Told after layout and before anything is painted, so nothing is seen to move.
  useResizeObserver(content, () => keepPlace());

  /**
   * Reads again the page around what is being read, which stays where it is.
   * False when there is nothing to stay at: the reader is at the end, or the
   * message has gone.
   *
   * A move that overtakes this and reads nothing itself leaves what was missed
   * still missing, so it is read again from where that move went.
   */
  async function reread(): Promise<boolean> {
    const before = timeline.list();
    while (timeline.list() === before) {
      keepPlace();
      if (atLatest.value || !anchor) return false;

      const move = start();
      try {
        const found = await timeline.around(anchor.id);
        if (move === moves) {
          if (!found) return false;
          await nextTick();
          keepPlace(true);
          return true;
        }
      } catch (cause) {
        if (move === moves) throw cause;
      } finally {
        end(move);
      }
      await until(landed).toBe(true);
    }
    return true;
  }

  /*
   * Runs an action once the timeline is showing the messages it will show.
   *
   * Three separate things can be missing, and each of them broke this on its
   * own. The first load is started by a watcher with immediate: true, so it runs
   * before the template has ever rendered and the ref holds null. The skeleton
   * occupies the timeline while loading is true, so a height read then belongs
   * to placeholder content. And nextTick returns before the browser has laid
   * anything out, so even the right element has the wrong height.
   *
   * Waiting on all three is what makes a room open at its newest message rather
   * than at the top. Bounded rather than a bare retry, so an empty room or a
   * reader who has navigated away does not leave a callback running every frame.
   */
  function onTimeline(action: (list: HTMLElement) => void): Promise<void> {
    let attempts = 0;
    // Settled once the action has run, or there has turned out to be nothing to
    // run it on.
    let settle = () => {};
    const settled = new Promise<void>((resolve) => (settle = resolve));

    const attempt = () => {
      const list = element.value;

      // document.contains matters as much as the null check. A room that was
      // already open leaves the ref pointing at the previous render's element,
      // which is detached: scrolling it succeeds silently and moves nothing on
      // screen, which is why rooms kept opening at the top.
      const ready =
        list && document.contains(list) && !loading.value && list.querySelector('[id^="message-"]');

      if (ready) {
        // setTimeout rather than requestAnimationFrame: rAF is suspended in a
        // background or unfocused tab, so a room restored into one would open at
        // the top and stay there. A zero timeout still lands after the browser
        // has laid the timeline out, and it runs whether or not anything is
        // painting.
        setTimeout(() => {
          action(list);
          settle();
        }, 0);
        return;
      }

      // About a second in total: far longer than a mount and a render take, and
      // still finite when there is nothing to scroll to.
      if (++attempts > 60) return settle();
      setTimeout(attempt, 16);
    };

    void nextTick(attempt);
    return settled;
  }

  /**
   * Scrolls to one message and marks it, if it is loaded.
   *
   * The highlight matters as much as the scroll: landing in the middle of a
   * conversation with no sign of which message was meant leaves the reader to
   * work it out from search terms they have already stopped looking at. It fades
   * rather than persisting, because it describes how you arrived rather than
   * anything about the message.
   */
  async function show(eventId: string): Promise<boolean> {
    let shown = false;
    await onTimeline((list) => {
      const row = list.querySelector<HTMLElement>(`[id="message-${CSS.escape(eventId)}"]`);
      if (!row) return;

      shown = true;
      row.scrollIntoView({ block: "center" });
      keepPlace();
      row.classList.add("just-found");
      setTimeout(() => row.classList.remove("just-found"), 2000);
    });
    return shown;
  }

  function scrollToLatest() {
    return onTimeline((list) => {
      list.scrollTop = list.scrollHeight;
      keepPlace();
      measure();
    });
  }

  return {
    atLatest,
    measure,
    start,
    next,
    end,
    /** Whether a move is still the last one made. */
    is: (move: number) => move === moves,
    show,
    scrollToLatest,
    reread,
  };
}
