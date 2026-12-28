import * as Api from "#bindings/api";

import type { OtherBaraza } from "#layers/ui/app/composables/useOtherBaraza";

/** Goes to a page of another baraza, which this application keeps a list of. */
export function useAnotherBaraza(): OtherBaraza {
  const { servers, refresh, use } = useServers();
  const { user, refresh: refreshUser } = useAuth();
  const { unfinished } = useUnfinished();
  const router = useRouter();
  const { $localeRoute: localeRoute } = useI18n();

  /** The one on the list, which may be written there in another way. */
  async function listed(url: string) {
    await refresh();
    const { origin } = new URL(url);
    return servers.value.find((server) => new URL(server.url).origin === origin);
  }

  async function open(url: string, signal: AbortSignal) {
    const { origin, pathname } = new URL(url);
    if (unfinished().length) return "busy";
    const server = await listed(url);
    // One on the list is known to be a baraza, and may not say so to a stranger.
    if (!server) {
      try {
        await Api.Service.Reachable(origin);
      } catch {
        return "noAnswer";
      }
    }
    // It may have taken its time, and they may have begun something meanwhile.
    if (signal.aborted) return "stopped";
    if (unfinished().length) return "busy";
    await use(server?.url ?? origin);

    // By the sign-in page, as from the list, so that nothing of this one stays
    // on screen. It goes straight on where somebody is still signed in.
    await router.push(localeRoute({ name: "signin", query: { next: pathname } }));
    // Out of reach, it is not whoever was at the baraza before.
    const { who } = await Api.Service.SessionHere(false);
    await refreshUser(who || "nobody");
    // An invitation is for somebody with no account there too.
    if (user.value || pathname.startsWith("/invite/")) await router.push(pathname);
    return "opened";
  }

  return { known: async (url) => Boolean(await listed(url)), open };
}
