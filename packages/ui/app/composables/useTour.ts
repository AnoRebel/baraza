import type { DriveStep } from "driver.js";

import {
  afterReaching,
  afterSeeing,
  nextOffered,
  nothingSeen,
  onScreen,
  readProgress,
  resumeAt,
  shouldOffer,
  type Progress,
  type TourName,
} from "#layers/ui/app/lib/tours";

/*
 * storageKey holds what somebody has been shown, in this browser.
 *
 * Keyed by account rather than by browser, because the record answers "has
 * this person seen this" and a shared machine has more than one person. The
 * library's own persistence is a single global key, which would have shown a
 * new colleague a tour marked complete by whoever used the laptop before them.
 *
 * The account is where this actually lives — a tour given on the web client
 * should not be given again on the desktop one. This is the copy that answers
 * immediately: the server's takes a request to reach, and a tour decided
 * against a moment ago should not reappear while that is in flight.
 */
function storageKey(who: string): string {
  return `baraza.tours.${who}`;
}

/*
 * What is on its way to the account, one after another: how far somebody read
 * must not arrive after, and undo, that they finished.
 */
let saving: Promise<unknown> = Promise.resolve();

/**
 * Introductions to parts of the application, given once.
 *
 * A tour is worth showing to somebody who has not seen it and an obstacle to
 * everybody else, so the whole of this is about not showing one twice. Skipping
 * counts as seeing: somebody who dismissed a tour said what they thought of it
 * more clearly than somebody who sat through it.
 */
export function useTour() {
  const { user } = useAuth();
  const api = useApi();
  const { $ts } = useI18n();

  /** Who this progress belongs to, or nobody when signed out. */
  const owner = computed(() => user.value?.id ?? "");

  /**
   * What the server holds, once it is known.
   *
   * Shared across every caller of this composable, so the fetch happens once
   * rather than per component that might give a tour. With whose it is, since
   * somebody else may sign in without the page being opened again.
   */
  const fromServer = useState<{ who: string; progress: Progress } | null>(
    "tour-progress",
    () => null,
  );
  const asked = useState("tour-progress-asked", () => "");

  function readLocally(): Progress {
    if (import.meta.server || !owner.value) return nothingSeen();

    try {
      return readProgress(localStorage.getItem(storageKey(owner.value)));
    } catch {
      // A private window, or storage that is refused. One tour offered again
      // is the whole cost.
      return nothingSeen();
    }
  }

  /**
   * What has been seen, from whichever source knows.
   *
   * The server wins where it has answered, because it is the record that
   * follows somebody between clients. Until it has, this browser's own copy
   * answers — so a tour dismissed a moment ago stays dismissed rather than
   * reappearing while a request is in flight.
   */
  function read(): Progress {
    const known = fromServer.value;
    return known && known.who === owner.value ? known.progress : readLocally();
  }

  function write(progress: Progress) {
    if (import.meta.server || !owner.value) return;

    fromServer.value = { who: owner.value, progress };

    try {
      localStorage.setItem(storageKey(owner.value), JSON.stringify(progress));
    } catch {
      // The tour still works in this browser; it simply will not be
      // remembered here. The server's copy is the one that matters.
    }
  }

  /**
   * And to the account, so the next client already knows.
   *
   * Failures are swallowed: the tour has been given, this browser has recorded
   * it, and refusing to run a tour because a request failed would be a worse
   * answer than one being offered again on another device.
   */
  function publish(progress: Progress) {
    if (import.meta.server || !owner.value) return;

    const who = owner.value;
    saving = saving
      .then(() => who === owner.value && api.put("/api/me/preferences/tours", progress))
      .catch(() => {
        // Offline, or signed out between reading and writing.
      });
  }

  /**
   * Fetches what the account holds, once, or again when asked to.
   *
   * Called before deciding whether to offer a tour rather than on mount: most
   * screens never give one, and a request from every screen that might would
   * be a request on every navigation.
   */
  async function load(again = false) {
    const who = owner.value;
    if (import.meta.server || !who || (asked.value === who && !again)) return;
    asked.value = who;

    try {
      await saving;
      const stored = await api.get<unknown>("/api/me/preferences/tours");
      if (who === owner.value) {
        fromServer.value = { who, progress: readProgress(JSON.stringify(stored)) };
      }
    } catch {
      // Nothing reachable. This browser's own copy answers, which is what it
      // did before any of this existed.
    }
  }

  /**
   * Whether this tour has still to be given.
   *
   * Asks the account first. A tour given on another client is one this person
   * has seen, and offering it again because this browser has no record is the
   * whole thing being avoided.
   */
  async function offered(tour: TourName): Promise<boolean> {
    await load();
    return shouldOffer(read(), tour);
  }

  /** Which introduction to offer on this screen, if any. */
  async function next(path: string): Promise<TourName | undefined> {
    await load();
    return nextOffered(read(), path);
  }

  /**
   * Takes down the tour currently on screen, if any.
   *
   * Held so it can be taken down when the screen it describes goes away. A
   * tour pointing at a sidebar that has been navigated away from is pointing
   * at nothing, and driver.js answers that by marking an empty div and
   * trapping Tab inside its own buttons.
   */
  let takeDown: (() => void) | undefined;

  /**
   * Gives a tour, from wherever it was last left.
   *
   * Loaded on demand rather than bundled into the application: an
   * introduction is seen once and then never again, and everybody would carry
   * the weight of it on every visit thereafter.
   *
   * A step pointing at something that is not on the screen is passed over.
   * wanted is asked last of all, since somebody may have moved on or begun
   * something while this was loading.
   */
  async function give(tour: TourName, steps: DriveStep[], wanted: () => boolean) {
    if (import.meta.server) return;

    const { driver } = await import("driver.js");
    // The stylesheet travels with it, for the same reason — the library's
    // own, then ours over the top of it.
    await import("driver.js/dist/driver.css");
    await import("#layers/ui/app/assets/css/tour.css");

    // Asked again: another device left open may have given it since.
    await load(true);
    if (takeDown || !wanted() || !shouldOffer(read(), tour)) return;

    // Each with its place among them all, which is what is recorded: the next
    // device may be one that can show the rest.
    const shown = steps
      .map((step, place) => ({ step, place }))
      .filter(({ step }) => onScreen(String(step.element)));
    if (!shown.length) return;

    const from = shown.findIndex(({ place }) => place >= resumeAt(read(), tour));
    const before = document.activeElement as HTMLElement | null;

    /*
     * Reaching the end and leaving early are different answers.
     *
     * Somebody who closed a tour, pressed Escape or clicked away has decided
     * something about it, and asking again would be ignoring that. Somebody
     * whose tab was closed, or who navigated off mid-step, has decided
     * nothing — so that one is left offered, and resumes where it stopped.
     *
     * Without this distinction the resume is unreachable: every exit marks
     * the tour seen, and a tour that is never offered again is never resumed.
     */
    const instance = driver({
      showProgress: true,
      // driver.js fills {{current}} and {{total}} itself, so they are passed
      // through the translation as values rather than written into it.
      progressText: $ts("attachment.indexOfTotal", { index: "{{current}}", total: "{{total}}" }),
      nextBtnText: $ts("action.next"),
      prevBtnText: $ts("action.previous"),
      doneBtnText: $ts("action.done"),
      closeBtnLabel: $ts("action.close"),
      // The overlay is the point: everything but the thing being explained is
      // dimmed, so there is one place to look.
      overlayOpacity: 0.6,
      // Somebody who has understood should be able to leave at once.
      allowClose: true,
      steps: shown.map(({ step }) => step),
      /*
       * Published at every step. A closed tab says nothing on its way out, and
       * the account's record is the one read on coming back.
       */
      onHighlightStarted: () => {
        const at = instance.getActiveIndex();
        if (at === undefined) return;

        record(afterReaching(read(), tour, shown[at]!.place));
      },
      /*
       * Every deliberate way out, in one place.
       *
       * onDestroyStarted runs before the teardown and covers all of them —
       * the close button, Done on the last step, Escape, a click on the
       * overlay. The narrower hooks do not: onCloseClick misses Escape, and
       * onDestroyed is skipped entirely for a teardown begun inside another
       * hook. Both were tried, and both silently lost dismissals somebody had
       * clearly made, which meant being asked again on the next visit.
       *
       * Providing this disables the default teardown, so the destroy is ours.
       * Omitting it leaves a tour that nothing can close.
       */
      onDestroyStarted: () => {
        record(afterSeeing(read(), tour));
        takeDown?.();
        // The library goes back to what had the focus at the last step, which
        // past the first is a button of its own that is gone.
        if (before?.isConnected) before.focus();
      },
    });

    /*
     * Somebody using the very thing pointed at has understood it. What it
     * opens should not be under the overlay, so the tour goes, and carries on
     * from the next step another time.
     */
    const used = (event: MouseEvent) => {
      const pressed = (event.target as Element).closest<HTMLElement>("a, button");
      const at = instance.getActiveIndex();
      if (at === undefined || !pressed || !instance.getActiveElement()?.contains(pressed)) return;

      const next = shown[at + 1];
      record(next ? afterReaching(read(), tour, next.place) : afterSeeing(read(), tour));

      // What the press opened may have the keyboard already, and taking the
      // tour down would move it.
      const holds = document.activeElement as HTMLElement | null;
      const elsewhere = holds && holds !== document.body && !holds.closest(".driver-popover");
      takeDown?.();
      (elsewhere ? holds : pressed).focus();
    };
    document.addEventListener("click", used);

    takeDown = () => {
      document.removeEventListener("click", used);
      takeDown = undefined;
      instance.destroy();
    };
    instance.drive(from < 0 ? shown.length - 1 : from);
  }

  /** Here and on the account. */
  function record(progress: Progress) {
    write(progress);
    publish(progress);
  }

  /**
   * Takes the introduction down without marking it seen.
   *
   * For leaving the screen it describes, which is not somebody dismissing it:
   * they should still be offered it when they come back.
   */
  function withdraw() {
    takeDown?.();
  }

  /**
   * Forgets tours, so they can be given again.
   *
   * Offered because somebody who wants to see an introduction again should be
   * able to ask, and because a tour is not a thing to be locked out of.
   */
  function forget(...tours: TourName[]) {
    const { seen, reached } = read();

    // Published too, or asking to see a tour again would work on this device
    // and nowhere else.
    record({
      seen: seen.filter((name) => !tours.includes(name)),
      reached: { ...reached, ...Object.fromEntries(tours.map((tour) => [tour, 0])) },
    });
  }

  return { offered, next, give, forget, withdraw };
}
