import * as Api from "#bindings/api";

/** Counts what was chosen here, as an answer from before that is out of date. */
let chosen = 0;

/**
 * "Keep messages off my lock screen", for the desktop's banners.
 *
 * The setting is the account's, the same one the web client applies to its
 * push notifications: a banner on a desktop is read by whoever is at the
 * screen just as a lock screen is. Go raises the banners, and keeps the words
 * back until it is told whose may be shown.
 */
export function useBannerPrivacy() {
  const hide = useState("banner-privacy", () => false);
  const api = useApi();
  const { user } = useAuth();
  const here = () => user.value?.address ?? "";

  function is(who: string, hidden: boolean) {
    // Somebody else's by now, who have their own.
    if (who !== here()) return;
    hide.value = hidden;
    void Api.Service.KeepContentPrivate(who, hidden).catch(() => {});
  }

  /** Reads the account's setting and passes it on. */
  async function refresh() {
    const who = here();
    const before = chosen;
    const preference = await api.get<{ hide: boolean }>("/api/me/preferences/hide-push-content");
    if (before === chosen) is(who, preference.hide);
  }

  /** Changes it on the account, then here; unchanged if the server refuses. */
  async function set(wanted: boolean) {
    const who = here();
    await api.put("/api/me/preferences/hide-push-content", { hide: wanted });
    chosen++;
    is(who, wanted);
  }

  return { hide, refresh, set };
}
