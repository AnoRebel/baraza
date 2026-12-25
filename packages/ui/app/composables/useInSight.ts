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
 * Looked for along the lower edge, at a quarter, a half and three quarters of
 * the width, of which two must be the list: something small there hides
 * nothing, and something large hides it, even when it leaves a strip of the
 * list at each side, as an expanded call does.
 *
 * On a phone a docked call over the end of the list hides it too, until it is
 * moved or ended: what lies under it is covered.
 */
function isUncovered(list: HTMLElement): boolean {
  const { left, width, bottom } = list.getBoundingClientRect();
  const places = [0.25, 0.5, 0.75].map((part) => left + width * part);
  const drawn = places.filter((x) => list.contains(document.elementFromPoint(x, bottom - 12)));
  return drawn.length >= 2;
}
