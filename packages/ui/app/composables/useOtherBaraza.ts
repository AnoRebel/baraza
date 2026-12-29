/**
 * Going to a baraza other than the one in use.
 *
 * Only the desktop application can: it keeps a list of them. A browser is at
 * the one that served it, and opens another as any other link.
 */
export interface OtherBaraza {
  /** The address of the one in use, or empty where none is. */
  using(): Promise<string>;
  /** Whether it is already on this person's list. */
  known(url: string): Promise<boolean>;
  /**
   * Opens a page of it, adding it to the list first where it is not there.
   *
   * Nothing is changed unless it says "opened": nothing may answer, there may
   * be something here that leaving would cut short, and the signal says that
   * nobody is waiting for it any more. "unsure" is where something answered and
   * did not say that it is a baraza, as a private one does not. Whoever wants it
   * all the same asks with `anyway`. `leadsTo` is another address, which this
   * one leads to, and `unsure` whether what is there did not say either.
   */
  open(
    url: string,
    signal: AbortSignal,
    anyway?: boolean,
  ): Promise<
    "opened" | "unsure" | "noAnswer" | "busy" | "stopped" | { leadsTo: string; unsure: boolean }
  >;
}

export const otherBarazaKey = Symbol("baraza.other") as InjectionKey<OtherBaraza>;

export const useOtherBaraza = () => inject(otherBarazaKey, null);
