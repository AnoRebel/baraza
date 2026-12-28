/**
 * Going to a baraza other than the one in use.
 *
 * Only the desktop application can: it keeps a list of them. A browser is at
 * the one that served it, and opens another as any other link.
 */
export interface OtherBaraza {
  /** Whether it is already on this person's list. */
  known(url: string): Promise<boolean>;
  /**
   * Opens a page of it, adding it to the list first where it is not there.
   *
   * Nothing is changed unless it says "opened": it may not answer as a baraza,
   * there may be something here that leaving would cut short, and the signal
   * says that nobody is waiting for it any more.
   */
  open(url: string, signal: AbortSignal): Promise<"opened" | "noAnswer" | "busy" | "stopped">;
}

export const otherBarazaKey = Symbol("baraza.other") as InjectionKey<OtherBaraza>;

export const useOtherBaraza = () => inject(otherBarazaKey, null);
