import { useIntervalFn } from "@vueuse/core";

/**
 * Whether what is at the end of a list is really in front of the reader.
 *
 * Asked of the page itself, by what is drawn there, so that anything covering
 * the list counts, and so does a tab it is hidden in: a panel over it on a
 * phone, a picture shown full screen, a dialog that dims the page behind it.
 */
export function useInSight(element: Ref<HTMLElement | null>, onReturn: () => void) {
  let inSight = true;

  /** Looks now. When it is out of sight, onReturn is called once it is back. */
  function look(): boolean {
    const list = element.value;
    inSight = Boolean(list) && !document.hidden && isUncovered(list!);
    return inSight;
  }

  // Nothing says that something has stopped covering something else.
  useIntervalFn(() => {
    if (!inSight && look()) onReturn();
  }, 500);

  return look;
}

/**
 * Looked for at three places along the lower edge, of which two must be the
 * list: something small there hides nothing, and something large that leaves a
 * strip of the list at one side, as an expanded call does, hides it.
 *
 * On a phone a docked call over the end of the list hides it too, until it is
 * moved or ended: what lies under it is covered.
 */
function isUncovered(list: HTMLElement): boolean {
  const { left, right, bottom } = list.getBoundingClientRect();
  const places = [left + 12, (left + right) / 2, right - 24];
  const drawn = places.filter((x) => list.contains(document.elementFromPoint(x, bottom - 12)));
  return drawn.length >= 2;
}
