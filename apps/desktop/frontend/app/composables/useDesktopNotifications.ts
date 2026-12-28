import { Events } from "@wailsio/runtime";
import * as Api from "#bindings/api";
import * as Notify from "#bindings/notify";

import { menuEvents } from "~/lib/menu-events";

/**
 * System notifications, which are the ones that arrive when nobody is looking.
 *
 * The interface has its own — a bell with a count and a panel — and those keep
 * working exactly as they do in a browser. These are the other kind, and the
 * reason for installing an application rather than keeping a tab open.
 *
 * Both are shown for the same message. Somebody who dismissed a banner without
 * reading it has not read it, so a count that left it out would be lying.
 */
export function useDesktopNotifications() {
  const allowed = useState("notifications-allowed", () => false);

  /** Whether this machine will show them, asked fresh rather than assumed. */
  async function refresh() {
    allowed.value = await Notify.Service.MayNotify();
  }

  /**
   * Asks for permission.
   *
   * Called when somebody turns notifications on, not at startup: an
   * application that asks before showing anything is asking about something
   * nobody has an opinion on yet, and the usual answer to that is no — which
   * on some platforms cannot be undone from inside the application.
   */
  async function ask(): Promise<boolean> {
    allowed.value = await Notify.Service.AskToNotify();
    return allowed.value;
  }

  return { allowed, refresh, ask };
}

/**
 * Takes an activated notification to the conversation it was about.
 *
 * Registered once, from the root component. Pressing a notification is
 * somebody saying "show me this", and an application that only came to the
 * front would have understood half of it.
 */
export function useNotificationOpens() {
  const router = useRouter();
  const { $localeRoute: localeRoute } = useI18n();
  const { user, refresh } = useAuth();
  const { use } = useServers();

  onMounted(() => {
    async function open() {
      // Handed over once, so asking when nothing was pressed is harmless.
      const target = await Notify.Service.Opening();
      if (!target?.room) return;

      /*
       * By name, like every other navigation here: a conversation's own
       * identifier is a parameter of the route rather than part of a path, so
       * this keeps working whatever the locale strategy prefixes.
       */
      const conversation = localeRoute({
        name: "rooms-id",
        params: { id: target.room },
        // The message to scroll to, where the notification was about one. In a
        // thread, that opens the thread.
        query: target.message ? { at: target.message, jump: String(Date.now()) } : {},
      });

      /*
       * One from another baraza is there, not here. Changed to on the sign-in
       * page, as choosing one from the list is, so that nothing of this one
       * stays on screen; and passed straight through where the session there
       * still holds.
       */
      if (target.server && target.server !== (await Api.Service.CurrentServer())) {
        await use(target.server);
        await router.push(
          localeRoute({ name: "signin", query: { next: router.resolve(conversation).fullPath } }),
        );
        await refresh();
        if (!target.who || user.value?.address !== target.who) return;
      }
      await router.push(conversation);
    }

    onBeforeUnmount(Events.On(menuEvents.openConversation, () => void open()));
    // One may have been pressed before the page was there to hear of it.
    void open();
  });
}
