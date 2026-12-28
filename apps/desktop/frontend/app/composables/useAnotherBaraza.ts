import type { OtherBaraza } from "#layers/ui/app/composables/useOtherBaraza";

/** Goes to a page of another baraza, which this application keeps a list of. */
export function useAnotherBaraza(): OtherBaraza {
  const { servers, refresh, add } = useServers();
  const { user, refresh: refreshUser } = useAuth();
  const { unfinished } = useUnfinished();
  const router = useRouter();
  const { $localeRoute: localeRoute } = useI18n();

  async function known(url: string) {
    await refresh();
    const { origin } = new URL(url);
    return servers.value.some((server) => new URL(server.url).origin === origin);
  }

  async function open(url: string) {
    if (unfinished().length) return "busy";
    const { origin, pathname } = new URL(url);
    if (await add(origin)) return "noAnswer";

    // By the sign-in page, as from the list, so that nothing of this one stays
    // on screen. It goes straight on where somebody is still signed in.
    await router.push(localeRoute({ name: "signin", query: { next: pathname } }));
    await refreshUser();
    // An invitation is for somebody with no account there too.
    if (user.value || pathname.startsWith("/invite/")) await router.push(pathname);
    return "opened";
  }

  return { known, open };
}
