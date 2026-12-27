import { useEventListener, useIntersectionObserver, useIntervalFn } from "@vueuse/core";
import { isOwnAddress } from "#layers/ui/app/lib/names";

/** How long a message has to stay on the screen, so that passing it does not count. */
const longEnough = 500;

/**
 * Reports the messages of a list that have been on the reader's screen.
 *
 * Which of them are in the list is the browser's to say. Whether the list is in
 * front of the reader is asked of the page itself, by what is drawn there, so
 * that anything covering it counts, and so does a tab it is hidden in: a panel
 * over it on a phone, a picture shown full screen, a dialog that dims the page.
 *
 * Answers with what to call when something is added at the end for a reader who
 * is there: if the list is out of sight just then, onReturn is called once it
 * is back.
 */
export function useInSight(
  element: Ref<HTMLElement | null>,
  roomId: Ref<string>,
  /** What the list has drawn, or nothing for somebody only looking in. */
  messages: () => { id: string; sender: string; removed: boolean }[],
  onReturn: () => void,
) {
  const seen = useSeen();
  const { user } = useAuth();

  /** Whose being seen anybody waits for. */
  const others = computed(
    () =>
      new Set(
        messages()
          .filter(({ removed, sender }) => !removed && !isOwnAddress(user.value, sender))
          .map(({ id }) => id),
      ),
  );
  const rows = shallowRef<HTMLElement[]>([]);
  const inList = new Set<HTMLElement>();
  /** Since when each has been on the screen without a break. */
  let since = new Map<string, number>();
  let missed = false;

  const idOf = (row: HTMLElement) => row.dataset.messageId!;

  watch(
    [element, others],
    () => {
      inList.clear();
      rows.value = [
        ...(element.value?.querySelectorAll<HTMLElement>("[data-message-id]") ?? []),
      ].filter((row) => others.value.has(idOf(row)));
    },
    { flush: "post", immediate: true },
  );
  useIntersectionObserver(
    rows,
    (entries) => {
      for (const { target, isIntersecting } of entries) {
        const row = target as HTMLElement;
        if (isIntersecting) inList.add(row);
        else {
          inList.delete(row);
          since.delete(idOf(row));
        }
      }
    },
    { root: element },
  );
  useEventListener(document, "visibilitychange", () => since.clear());

  const inFront = () => Boolean(element.value) && !document.hidden && isUncovered(element.value!);

  // Nothing says that something has stopped covering something else.
  useIntervalFn(() => {
    const before = since;
    since = new Map();
    const untold = [...inList].filter((row) => !seen.has(idOf(row)));
    if ((!untold.length && !missed) || !inFront()) return;
    if (missed) {
      missed = false;
      onReturn();
    }

    const now = Date.now();
    const list = element.value!.getBoundingClientRect();
    for (const row of untold) {
      if (!isMostlyIn(row.getBoundingClientRect(), list)) continue;
      const from = before.get(idOf(row)) ?? now;
      if (now - from >= longEnough) seen.add(roomId.value, idOf(row));
      else since.set(idOf(row), from);
    }
  }, 200);

  return () => {
    missed ||= !inFront();
  };
}

/** Whether half of a message is in the list, or half of the list is filled by it. */
function isMostlyIn(row: DOMRect, list: DOMRect): boolean {
  const drawn = Math.min(row.bottom, list.bottom) - Math.max(row.top, list.top);
  return drawn >= Math.min(row.height, list.height) / 2;
}

/**
 * Looked for at a quarter, a half and three quarters of the width, of which two
 * must be the list: something small there hides nothing, and something large
 * hides it, even when it leaves a strip of the list at each side, as an
 * expanded call does. A little above the lower edge, since a reminder at the
 * foot of the page reaches just over that and hides hardly anything.
 *
 * The way back to the latest is part of the conversation, so it is looked past,
 * however wide its words are.
 *
 * On a phone a docked call over the end of the list hides it too, until it is
 * moved or ended: what lies under it is covered.
 */
function isUncovered(list: HTMLElement): boolean {
  const { left, width, bottom } = list.getBoundingClientRect();
  const places = [0.25, 0.5, 0.75].map((part) => left + width * part);
  const drawn = places.filter((x) =>
    list.contains(
      document.elementsFromPoint(x, bottom - 40).find((one) => !one.closest("[data-way-back]"))!,
    ),
  );
  return drawn.length >= 2;
}
