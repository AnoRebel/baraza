import type { Appearance as StoredAppearance } from "@baraza/types";
import {
  ACCENT_PAIR_STORAGE_KEY,
  ACCENT_STORAGE_KEY,
  APPEARANCES,
  PALETTES,
  PALETTE_STORAGE_KEY,
  THEME_STORAGE_KEY,
  deriveAccent,
  isAppearance,
  isMaterial,
  isPalette,
  type AccentRefusal,
  type Appearance,
  type Palette,
} from "#layers/ui/app/lib/theme";
import { loadMaterials } from "#layers/ui/app/lib/materials";

/** What somebody has chosen, rather than what is currently shown. */
export type ThemePreference = Appearance;

/**
 * What the interface looks like.
 *
 * Three independent choices — the palette, light or dark, and the accent —
 * each of which somebody may set without disturbing the others. Somebody who
 * likes the warm palette in dark with their team's green has made three
 * decisions, and a single list of named combinations would have to enumerate
 * their product.
 *
 * Light or dark has three settings rather than two: "auto" follows the device,
 * which is what most people want and what somebody who has never opened this
 * gets — and it is a real choice rather than the absence of one, since
 * somebody who set dark on a device that is currently light meant dark.
 *
 * All of it is applied by a script in the document head before the first
 * paint. This composable changes it afterwards, and must apply the same rules
 * that script does or the interface would shift on the first interaction.
 */
export function useTheme() {
  const preference = useState<Appearance>("theme", () => "auto");
  const palette = useState<Palette>("palette", () => "default");
  /** Empty means the palette's own accent, which is the common case. */
  const accent = useState<string>("accent", () => "");

  const api = useApi();
  /** What the account holds, shared with the appearance sync that reads it. */
  const onAccount = useState<StoredAppearance | undefined>("appearance-mine", () => undefined);
  /** Asking the account, while that is under way: once for everybody waiting. */
  const asking = useState<Promise<void> | undefined>("appearance-asking", () => undefined);
  /**
   * What was chosen here before the account answered, which neither its answer
   * nor the operator's defaults may undo.
   *
   * Kept separately from the values above because "chose the default palette"
   * and "chose nothing" have to stay distinguishable: an operator who changes
   * the instance's palette should move everybody who chose nothing, and nobody
   * who chose.
   */
  const early = useState<Partial<StoredAppearance>>("appearance-early", () => ({}));
  /** The saving under way, if any. */
  const saving = useState<symbol | undefined>("appearance-saving", () => undefined);
  /** Who is signed in, as useAuth keeps it. */
  const user = useState<{ id: string } | null>("auth.user", () => null);

  /** Whether dark is what should currently be shown. */
  function resolve(choice: Appearance): boolean {
    if (choice === "dark") return true;
    if (choice === "light") return false;

    // Auto: whatever the device says, and dark when it says nothing — which
    // matches the palette, whose dark rule applies unless light is asked for.
    return !import.meta.server && window.matchMedia("(prefers-color-scheme: dark)").matches;
  }

  function apply(choice: Appearance) {
    if (import.meta.server) return;

    // High contrast is drawn dark whatever was chosen: it has one set of
    // colours, and the stylesheet's dark rules are what the rest key off.
    const dark = resolve(choice) || document.documentElement.hasAttribute("data-contrast");
    const classes = document.documentElement.classList;
    classes.toggle("dark", dark);
    classes.toggle("light", !dark);
  }

  /**
   * Sets the accent for each appearance, or clears both.
   *
   * Two properties rather than one, read by the stylesheet's own light and
   * dark blocks: an override that set a single --primary would apply the same
   * shade to both and be unreadable in one of them.
   */
  function applyAccent(light: string | null, dark: string | null) {
    const style = document.documentElement.style;

    if (light && dark) {
      style.setProperty("--accent-light", light);
      style.setProperty("--accent-dark", dark);
    } else {
      style.removeProperty("--accent-light");
      style.removeProperty("--accent-dark");
    }
  }

  /**
   * Puts a palette on the page.
   *
   * A material's stylesheet is fetched first, the first time one is chosen,
   * so the page never carries a material's name with none of its rules — which
   * would show the default with the wrong corners for as long as the fetch
   * took. Checked again once it arrives, in case somebody chose something else
   * meanwhile.
   */
  function showPalette(choice: Palette) {
    const root = document.documentElement;
    const show = () => {
      if (palette.value !== choice) return;
      /*
       * The default is the absence of the attribute rather than
       * data-theme="default": the stylesheet's own :root rules are the default
       * palette, and marking it would mean writing them twice.
       */
      if (choice === "default") root.removeAttribute("data-theme");
      else root.setAttribute("data-theme", choice);
    };
    if (isMaterial(choice)) void loadMaterials().then(show);
    else show();
  }

  /** Stores a choice, or gives up quietly when storage refuses. */
  function remember(key: string, value: string) {
    try {
      if (value) localStorage.setItem(key, value);
      else localStorage.removeItem(key);
    } catch {
      // A private window may refuse to store it. The choice still applies for
      // this session, which is better than refusing to change the theme.
    }
  }

  /** Stores the accent somebody chose, and the shades the head script draws. */
  function rememberAccent(colour: string) {
    const derived = colour ? deriveAccent(colour) : undefined;
    const usable = derived && "light" in derived;
    remember(ACCENT_STORAGE_KEY, usable ? colour : "");
    remember(ACCENT_PAIR_STORAGE_KEY, usable ? JSON.stringify(derived) : "");
  }

  /**
   * Makes these the account's choices, and this browser's too, so that the
   * next start opens in these colours instead of changing to them.
   */
  function hold(mine: StoredAppearance) {
    onAccount.value = mine;
    remember(PALETTE_STORAGE_KEY, mine.palette === "default" ? "" : mine.palette);
    rememberAccent(mine.accent);
    // Empty is no choice, and leaves the one made on this device alone.
    if (mine.mode) remember(THEME_STORAGE_KEY, mine.mode);
  }

  /**
   * Asks what the account holds, unless that is known, and takes it except
   * where something was chosen here while the answer was on its way.
   *
   * No answer is not an error: somebody signed out or offline still has what
   * this browser remembers, which was applied before the first paint.
   */
  function ask(): Promise<void> {
    if (onAccount.value) return Promise.resolve();
    if (asking.value) return asking.value;

    const who = user.value?.id;
    const answer: Promise<void> = api
      .get<StoredAppearance>("/api/me/preferences/appearance")
      .then((held) => {
        // Somebody else may be here by now, and this is not about them.
        if (asking.value === answer && user.value?.id === who) hold({ ...held, ...early.value });
      })
      .catch(() => {})
      .finally(() => {
        if (asking.value === answer) asking.value = undefined;
      });
    asking.value = answer;
    return answer;
  }

  /** Lets go of one person's choices, before the next person's are known. */
  function forget() {
    onAccount.value = undefined;
    asking.value = undefined;
    early.value = {};
    saving.value = undefined;
    palette.value = "default";
    accent.value = "";
  }

  /**
   * Sends a choice to the server, where there is one to send to.
   *
   * The server keeps all three choices as one, so the other two have to be
   * what the account holds. Where that was never heard, it is asked for first:
   * sending nothing in their place would wipe what somebody had saved.
   *
   * One is sent at a time, and always the latest: two sent together may arrive
   * in either order, and the account would end on whichever was slower.
   *
   * Failures are swallowed deliberately. The choice has already been applied
   * and stored in this browser, so somebody signed out or offline still gets
   * the interface they asked for — and refusing to change the theme because a
   * request failed would be a worse answer than the theme not following them
   * to another client yet.
   */
  async function publish(changed: Partial<StoredAppearance>) {
    if (import.meta.server) return;

    /*
     * What the account holds, as it was last read, made what was just chosen.
     * Otherwise the copy read at startup outranks every later choice: somebody
     * who had saved Warm, and chose Cool, saw Warm come back the moment
     * anything made the sync settle again.
     */
    if (onAccount.value) hold({ ...onAccount.value, ...changed });
    else early.value = { ...early.value, ...changed };

    // The saving under way sends this too, once it gets there.
    if (saving.value) return;
    const mine = (saving.value = Symbol("saving"));
    await ask();

    let sent: StoredAppearance | undefined;
    while (saving.value === mine && onAccount.value && onAccount.value !== sent) {
      sent = onAccount.value;
      // Not signed in, or nothing reachable. It stays until the account is next read.
      await api.put<StoredAppearance>("/api/me/preferences/appearance", sent).catch(() => {});
    }
    if (saving.value === mine) saving.value = undefined;
  }

  function set(choice: Appearance) {
    preference.value = choice;
    apply(choice);
    remember(THEME_STORAGE_KEY, choice);
    void publish({ mode: choice });
  }

  function setPalette(choice: Palette) {
    palette.value = choice;

    if (!import.meta.server) showPalette(choice);

    remember(PALETTE_STORAGE_KEY, choice === "default" ? "" : choice);
    void publish({ palette: choice });
  }

  /**
   * Sets the accent, or explains why not.
   *
   * Returns the refusal rather than throwing, because an unreadable colour is
   * something somebody chose and can choose differently — not an error in the
   * application. An empty value clears the override and returns the palette's
   * own accent, which is always readable.
   */
  function setAccent(colour: string): { refused?: AccentRefusal["reason"] } {
    const wanted = colour.trim();

    if (wanted) {
      /*
       * One colour becomes two shades of itself, because a single value cannot
       * be readable in both appearances: light mode draws near-white text on
       * the accent and dark mode near-black, so a shade dark enough for one is
       * too light for the other. The hue is kept, so what appears is
       * recognisably the colour that was asked for.
       */
      const derived = deriveAccent(wanted);
      if ("reason" in derived) return { refused: derived.reason };

      accent.value = wanted;
      if (!import.meta.server) applyAccent(derived.light, derived.dark);
    } else {
      accent.value = "";
      if (!import.meta.server) applyAccent(null, null);
    }

    rememberAccent(wanted);
    void publish({ accent: wanted });
    return {};
  }

  /*
   * Read once on the client, so the composable knows what the pre-paint script
   * already decided rather than starting from a default that disagrees with
   * what is on screen.
   */
  onMounted(() => {
    try {
      const stored = localStorage.getItem(THEME_STORAGE_KEY);
      if (isAppearance(stored)) preference.value = stored;

      const storedPalette = localStorage.getItem(PALETTE_STORAGE_KEY);
      if (isPalette(storedPalette)) palette.value = storedPalette;

      const storedAccent = localStorage.getItem(ACCENT_STORAGE_KEY);
      if (storedAccent) accent.value = storedAccent;
    } catch {
      // Unreadable storage means no stored preference, which is the default.
    }
  });

  /*
   * Somebody on auto follows their device while the application is open, not
   * only when it starts — changing the system theme at dusk should change this
   * too.
   */
  onMounted(() => {
    const query = window.matchMedia("(prefers-color-scheme: dark)");
    const follow = () => {
      if (preference.value === "auto") apply("auto");
    };

    query.addEventListener("change", follow);
    onUnmounted(() => query.removeEventListener("change", follow));
  });

  /**
   * Takes what the server knows, and applies whichever wins.
   *
   * The order is: what this person chose, then what the operator chose, then
   * what the palette itself carries. Each of the three resolves independently
   * — somebody may have chosen a palette and left the accent to the operator.
   *
   * Called with the operator's branding and, when signed in, this person's own
   * stored choice. Before this ran, the operator's accent was applied by a
   * watcher that cleared `--primary` whenever the operator had set none, which
   * silently wiped a person's own accent every time server information
   * reloaded.
   */
  function settle(operator: { accent?: string; palette?: string }, mine?: StoredAppearance) {
    if (import.meta.server) return;

    /*
     * The palette: this person's stored choice, then a choice they have just
     * made, then the operator's, then whatever is already applied.
     *
     * The second of those is the one that was missing, and it is what made the
     * toggle appear to do nothing. The operator's branding reports a palette
     * even when the operator has chosen none — "default" is a real palette, not
     * an absence — so it satisfied this chain and won. Somebody clicking "Warm"
     * saw the attribute set and then removed again within the same tick, as the
     * next run of the appearance watcher resolved the operator's default over
     * the top of them.
     *
     * `early` is the record of a deliberate choice in this session, which has
     * not reached the account yet. It outranks an operator default
     * for the same reason a stored choice does: the operator says what somebody
     * starts with, not what they must keep.
     *
     * So does what this browser remembers, until the account answers and where
     * nobody is signed in. The head script has already drawn it, and the
     * operator's put in its place for a moment is a page that changes colour
     * twice while it opens.
     */
    const remembered = (key: string) => {
      try {
        return (!mine && localStorage.getItem(key)) || "";
      } catch {
        return "";
      }
    };
    const wantedPalette =
      [mine?.palette, early.value.palette, remembered(PALETTE_STORAGE_KEY), operator.palette].find(
        isPalette,
      ) ?? palette.value;
    palette.value = wantedPalette;
    showPalette(wantedPalette);

    // Light or dark. The operator has no say here: it is a property of the
    // room somebody is sitting in, not of the instance they are using.
    if (isAppearance(mine?.mode)) {
      preference.value = mine.mode;
      apply(mine.mode);
    }

    /*
     * The accent, where an empty value means "inherit" rather than "clear".
     * Removing the property is only right when neither this person nor the
     * operator has set one — which is what the old watcher got wrong.
     */
    const wantedAccent =
      (mine ?? early.value).accent || remembered(ACCENT_STORAGE_KEY) || operator.accent || "";
    accent.value = wantedAccent;

    if (wantedAccent) {
      const derived = deriveAccent(wantedAccent);
      // A stored colour that cannot be derived is left unapplied rather than
      // applied badly: the palette's own accent is always readable.
      if ("light" in derived) applyAccent(derived.light, derived.dark);
      else applyAccent(null, null);
    } else {
      applyAccent(null, null);
    }
  }

  return {
    preference,
    set,
    settle,
    ask,
    forget,
    palette,
    setPalette,
    palettes: PALETTES,
    appearances: APPEARANCES,
    accent,
    setAccent,
  };
}
