import * as Api from "#bindings/api";

/**
 * Sends a visitor to the step they are missing: a server, or signing in.
 *
 * Two gates rather than the web's one. The web is served from a server and so
 * always has one; the desktop client is installed once and pointed at whichever
 * server its owner belongs to, so before anything else it needs an address. Only
 * once a server is chosen does signing in mean anything.
 *
 * This is navigation, not enforcement: the server refuses every unauthorised
 * request on its own, so a visitor who skips the interface gains nothing.
 */
export default defineNuxtRouteMiddleware(async (to) => {
  const { $localeRoute: localeRoute } = useI18n();
  /*
   * Asked for before anything is awaited.
   *
   * useAuth injects the transport, and an injection needs the Nuxt context,
   * which is only reliably present in the synchronous part of a middleware.
   * Calling it after awaiting the current server threw "no API client has been
   * provided" — from a client that had provided one perfectly well.
   */
  const { signedIn, ready, refresh, setupStatus } = useAuth();

  // No server chosen yet — that is the first thing to fix, before any thought
  // of a session.
  const current = await Api.Service.CurrentServer();
  if (!current) {
    return navigateTo(localeRoute({ name: "servers" }));
  }

  // On a full load the session has not been resolved yet; without this a signed
  // in person opening a conversation directly would be bounced to sign in.
  //
  // Not asked where there is none, neither from this run nor kept from the last:
  // whoever was here then would be shown as signed in if the baraza cannot be
  // reached, and nothing would work once it could.
  if (!ready.value) {
    const here = await Api.Service.SessionHere(false);
    if (here.held) await refresh(here.who);
  }

  if (signedIn.value) return;

  /*
   * A server nobody has set up yet has no account to sign in to, so its first
   * visitor goes to setup — the web does the same. Guarded because the server
   * may be unreachable, and then signing in is the page that explains it, and
   * leads to the other servers. One that gives no answer is the same: nothing
   * is on the screen until this is over.
   */
  try {
    const status = await Promise.race([
      setupStatus(),
      new Promise<null>((resolve) => setTimeout(resolve, 5000, null)),
    ]);
    if (status?.setupRequired) return navigateTo(localeRoute({ name: "setup" }));
  } catch {
    // Unknown, so on to signing in.
  }

  return navigateTo(localeRoute({ name: "signin", query: { next: to.fullPath } }));
});
