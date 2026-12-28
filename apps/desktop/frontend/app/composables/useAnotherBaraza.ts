import * as Api from "#bindings/api";

import type { OtherBaraza } from "#layers/ui/app/composables/useOtherBaraza";

/** Goes to a page of another baraza, which this application keeps a list of. */
export function useAnotherBaraza(): OtherBaraza {
  const { listed, add } = useServers();
  const { user, refresh: refreshUser } = useAuth();
  const { unfinished } = useUnfinished();
  const router = useRouter();
  const { $localeRoute: localeRoute } = useI18n();

  async function open(url: string, signal: AbortSignal, anyway = false) {
    const { origin, pathname } = new URL(url);
    const held = () => (signal.aborted ? "stopped" : unfinished().length ? "busy" : undefined);
    const now = held();
    if (now) return now;
    const failure = await add(origin, { anyway, held });
    if (failure) return failure.reason === "refused" ? "noAnswer" : failure.reason;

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
