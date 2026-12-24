import { promiseTimeout, until, useInfiniteScroll, useScroll } from "@vueuse/core";

import type { useTimeline } from "#layers/ui/app/composables/useTimeline";

/**
 * Where the reader is in a conversation, and going somewhere else in it.
 *
 * Scrolling near either end of what is loaded reads the next page there,
 * without moving what is being read.
 */
export function useTimelinePlace(
  element: Ref<HTMLElement | null>,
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
    const list = element.value;
    if (!list) return;

    const move = moves;
    let fromEnd: number | undefined;
    // As the page is added and before it is drawn: the reader may have scrolled
    // while it was on its way.
    const stop = watch(timeline.events, () => (fromEnd = list.scrollHeight - list.scrollTop), {
      flush: "sync",
    });
    try {
      await timeline[direction]();
    } catch {
      // Asked again in a while, for as long as the reader stays here.
      await promiseTimeout(5000);
      return;
    } finally {
      stop();
    }
    if (move !== moves) return;

    onPage();
    await nextTick();
    if (direction === "older" && fromEnd !== undefined) {
      list.scrollTop = list.scrollHeight - fromEnd;
    }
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
      row.classList.add("just-found");
      setTimeout(() => row.classList.remove("just-found"), 2000);
    });
    return shown;
  }

  function scrollToLatest() {
    return onTimeline((list) => {
      list.scrollTop = list.scrollHeight;
      measure();
    });
  }

  /** The first message in view, and how to put it back where it is. */
  function reading() {
    const list = element.value;
    if (!list) return undefined;
    const top = list.getBoundingClientRect().top;
    const row = [...list.querySelectorAll<HTMLElement>("[data-message-id]")].find(
      (one) => one.getBoundingClientRect().bottom > top,
    );
    if (!row) return undefined;

    const { id } = row;
    const was = row.getBoundingClientRect().top;
    return {
      messageId: row.dataset.messageId!,
      async restore() {
        await nextTick();
        const now = document.getElementById(id)?.getBoundingClientRect().top;
        if (now !== undefined) list.scrollTop += now - was;
      },
    };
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
    reading,
  };
}
