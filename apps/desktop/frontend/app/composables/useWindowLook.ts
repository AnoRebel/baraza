import * as Shell from "#bindings/shell";
import type { Look } from "#bindings/shell";

/**
 * How the window lets through what is behind it.
 *
 * Only the desktop client has this: a browser tab cannot show what is behind
 * it. The default is solid, so somebody who finds it unreadable never meets it.
 *
 * A window keeps the look it opened with, so a choice is for the next time
 * Baraza opens and `pending` says when the two differ.
 */
export function useWindowLook() {
  const chosen = useState<Look>("window-look", () => ({ opacity: 100, blur: false, style: "" }));
  const opened = useState<Look>("window-look-opened", () => chosen.value);
  const canBlur = useState("window-can-blur", () => false);
  const styles = useState<string[]>("window-blur-styles", () => []);

  const pending = computed(
    () =>
      chosen.value.opacity !== opened.value.opacity ||
      // Neither shows on a solid window, so changing them there changes nothing.
      (chosen.value.opacity < 100 &&
        (chosen.value.blur !== opened.value.blur ||
          (chosen.value.blur && chosen.value.style !== opened.value.style))),
  );

  async function refresh() {
    const service = Shell.TranslucencyService;
    [opened.value, chosen.value, canBlur.value, styles.value] = await Promise.all([
      service.Opened(),
      service.Chosen(),
      service.CanBlur(),
      service.BlurStyles().then((list) => list ?? []),
    ]);
  }

  /**
   * Paints the page's ground at the alpha the window opened with.
   *
   * The window itself is left clear, so this is the only tint there is. Faint
   * text needs up to 94% behind it to stay readable over any desktop, so below
   * that it takes the full text colour.
   */
  async function matchTheWindow() {
    const { opacity } = await Shell.TranslucencyService.Opened();
    const root = document.documentElement;
    root.style.setProperty("--app-alpha", `${opacity}%`);
    root.toggleAttribute("data-see-through", opacity < 94);
  }

  async function choose(change: Partial<Look>) {
    chosen.value = { ...chosen.value, ...change };
    chosen.value = await Shell.TranslucencyService.Choose(chosen.value);
  }

  return { chosen, opened, pending, canBlur, styles, refresh, choose, matchTheWindow };
}
