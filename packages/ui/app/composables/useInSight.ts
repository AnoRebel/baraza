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

/** Looked for across the lower edge, so that something small there hides nothing. */
function isUncovered(list: HTMLElement): boolean {
  const { left, right, bottom } = list.getBoundingClientRect();
  return [left + 12, (left + right) / 2, right - 24].some((x) =>
    list.contains(document.elementFromPoint(x, bottom - 12)),
  );
}
