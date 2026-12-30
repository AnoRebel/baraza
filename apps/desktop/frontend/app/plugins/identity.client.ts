import * as Api from "#bindings/api";
import * as Notify from "#bindings/notify";

/**
 * Keeps Go told who is signed in.
 *
 * Go holds the live socket and raises the system notifications, so it needs to
 * know whose messages are this person's own — a banner for something somebody
 * just typed is the interruption that teaches people to switch notifications
 * off. Only the address travels, which is a label rather than a credential: the
 * session is already on the Go side and never comes back.
 *
 * Watched rather than called at each site. Signing out happens from the command
 * palette, which lives in the shared layer and cannot call a Wails binding, and
 * a session can also end because the server said so. Following the state covers
 * all of them, including the one nobody thought to wire up.
 */
export default defineNuxtPlugin({
  name: "baraza:identity",
  setup() {
    const { user } = useAuth();
    // Asked for here, in setup, and used whenever somebody signs in.
    const privacy = useBannerPrivacy();
    const { preferences } = useNotificationPreferences();
    const { $ts, $getLocale } = useI18n();

    /*
     * What banners say around the names in them, in this person's language.
     * Go raises the banners and has no translations, so it is handed the
     * words, with their placeholders left for it to fill.
     */
    function sendBannerWords() {
      const word = (key: string) =>
        $ts(`desktop.banners.${key}`, { name: "{name}", room: "{room}", count: "{count}" });
      void Api.Service.UseBannerWords({
        calling: word("calling"),
        directCall: word("directCall"),
        conference: word("conference"),
        inChannel: word("inChannel"),
        startingSoon: word("startingSoon"),
        startsTomorrow: word("startsTomorrow"),
        startsInHour: word("startsInHour"),
        startsInHours: word("startsInHours"),
        startsInMinute: word("startsInMinute"),
        startsInMinutes: word("startsInMinutes"),
        updateReady: $ts("update.newsTitle", { version: "{version}" }),
        replyNotSent: $ts("notification.actions.replyNotSent"),
        openToTryAgain: $ts("notification.actions.openToTryAgain"),
        replyMaybeNotSent: $ts("notification.actions.replyMaybeNotSent"),
        checkConversation: $ts("notification.actions.checkConversation"),
        signedOut: $ts("notification.actions.signedOut"),
        notMarkedRead: $ts("notification.actions.notMarkedRead"),
        openToRead: $ts("notification.actions.openToRead"),
        hiddenMessage: $ts("notification.privateBody"),
        missed: $ts("notification.reasons.grouped", { people: "{name}", count: "{count}" }),
      }).catch(() => {});
      // And on their buttons.
      void Notify.Service.UseWords({
        reply: $ts("action.reply"),
        writeReply: $ts("notification.actions.writeReply"),
        markRead: $ts("notification.actions.markRead"),
        decline: $ts("calls.decline"),
      }).catch(() => {});
    }
    watch(() => $getLocale(), sendBannerWords, { immediate: true });

    /** The last reading of whether words are hidden, while it is on its way. */
    let reading: Promise<void> | undefined;
    function readPrivacy() {
      const mine = privacy
        .refresh()
        .catch(() => {})
        .finally(() => {
          if (reading === mine) reading = undefined;
        });
      reading = mine;
    }

    watch(
      () => user.value,
      (now, last) => {
        // The next person has their own, which are read once they are here.
        if (last && last.id !== now?.id)
          preferences.value = { default: { level: "mentions", muted: false }, rooms: {} };

        const address = now?.address ?? "";
        if (address === (last?.address ?? "")) return;

        // Failure here costs a banner for one's own message, or one missed for
        // somebody else's. Neither is worth interrupting anything over.
        if (address) {
          // The same person, under a new username.
          const renamedFrom = last && last.id === now?.id ? last.address : "";
          void Api.Service.SignedInAs(address, renamedFrom).catch(() => {});
          // Whether their banners show what was written: an account setting,
          // so read once they are somebody.
          readPrivacy();
        } else {
          void Api.Service.SignedOut(last!.address).catch(() => {});
        }
      },
      { immediate: true },
    );

    // Go hides the words of messages until it knows whether they may be shown,
    // and forgets that with each change of baraza. Asked again each time the
    // connection opens, unless an answer is still on its way, or one that did not
    // come would hide them for good.
    window.addEventListener("baraza:connected", () => {
      if (user.value && !reading) readPrivacy();
    });

    // How much they want to hear of from each conversation, each time that is
    // read or changed.
    watch(
      [() => user.value?.address, preferences],
      ([address, chosen]) => {
        if (address) void Api.Service.UseChoices(address, chosen).catch(() => {});
      },
      { immediate: true },
    );
  },
});
