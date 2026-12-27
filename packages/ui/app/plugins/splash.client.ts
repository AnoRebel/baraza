/**
 * Takes away what is shown while Baraza opens (spa-loading-template.html) as
 * soon as the first page is ready. Its reasons are here because everybody
 * downloads that file as it is written, comments and all.
 *
 * - It is in the page itself, letters included, so it is there before any
 *   script. The letters are Bricolage Grotesque, only those the words need.
 * - The ground is the interface's own. A material or high contrast brings its
 *   own in a stylesheet that arrives later, so theirs are repeated there and
 *   the ground never changes on the way.
 * - The mark is white on the palette's accent, as the icon is, and on the
 *   light one in dark as well, since the dark one is made for black. Only high
 *   contrast keeps its own pair. splash.test.ts holds all these colours to the
 *   interface's.
 * - Nothing shows for the first moment, so a fast start has no flash of it.
 * - It gives way by itself after 15 seconds, so a page that breaks is never
 *   left covered. It is hidden from the first instant of that rule to the
 *   last, because an engine may stop a hair short of the end.
 * - Somebody who put it away gets the plain ground alone, so the page still
 *   does not change colour on the way, and it goes without a fade.
 * - That rule and the still ones are marked important because turning motion
 *   off ends every other animation at once.
 */
export default defineNuxtPlugin((nuxt) => {
  const splash = document.getElementById("splash");
  const wrapper = splash?.parentElement;
  if (!wrapper) return;

  // Nuxt finds the wrapper by its id and would drop it at once, with no fade.
  // Moving the splash out of it instead would start its animations again.
  wrapper.removeAttribute("id");

  nuxt.hooks.hookOnce("app:suspense:resolve", () => {
    const { motion, splash: shown } = document.documentElement.dataset;
    if (motion !== "full" || shown === "off") return wrapper.remove();
    splash.animate(
      { opacity: 0 },
      { duration: 200, easing: "ease-out", fill: "forwards" },
    ).onfinish = () => wrapper.remove();
  });
});
