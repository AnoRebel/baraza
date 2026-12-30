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

/** What has to be said before another baraza is opened from here. */
export interface LeavingQuestion {
  target: Notify.Target;
  /** Why it cannot simply be opened: absent where it can. "unknown" is one that was removed. */
  why?: "unknown" | "unreachable" | "signedOut";
  /** What is lost here by going. */
  losing: Array<"inCall" | "filesNotSent" | "fileOnItsWay">;
}

/** What going to another baraza would cut short in this one. */
export function useUnfinished() {
  const call = useCall();
  const inCall = () =>
    call.joining.value ||
    call.waitingIn.value?.outcome === "waiting" ||
    Object.keys(call.calls.value).length > 0;

  function unfinished(): LeavingQuestion["losing"] {
    const losing: LeavingQuestion["losing"] = [];
    if (inCall()) losing.push("inCall");
    // The page already says so, wherever the message box is.
    if (document.querySelector("[data-uploads]")) losing.push("filesNotSent");
    if (document.querySelector("[data-transfer-under-way]")) losing.push("fileOnItsWay");
    return losing;
  }
  return { inCall, unfinished };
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
  const call = useCall();
  const { inCall, unfinished } = useUnfinished();

  const question = ref<LeavingQuestion | null>(null);
  // Counts the presses, since the answer to an earlier one may come later.
  let latest = 0;
  // Changing baraza, which a later press waits for rather than cutting short.
  let changing: Promise<unknown> = Promise.resolve();
  /** The other baraza is being asked, and is taking a while over it. */
  const asking = ref(false);

  /*
   * By name, like every other navigation here: a conversation's own identifier
   * is a parameter of the route rather than part of a path, so this keeps
   * working whatever the locale strategy prefixes.
   */
  const conversation = (target: Notify.Target) =>
    localeRoute({
      name: "rooms-id",
      params: { id: target.room },
      // The message to scroll to, where the notification was about one. In a
      // thread, that opens the thread.
      query: target.message ? { at: target.message, jump: String(Date.now()) } : {},
    });

  async function open(target: Notify.Target) {
    const press = ++latest;
    question.value = null;
    asking.value = false;
    await changing;
    if (press !== latest) return;
    if (!target.server || target.server === (await Api.Service.CurrentServer())) {
      await router.push(conversation(target));
      return;
    }

    /*
     * One from another baraza is there, not here. Asked about first, from here:
     * going there ends a call and leaves what is being uploaded, which is a
     * poor price for a page that says it cannot be reached.
     */
    let page = "";
    const slow = setTimeout(() => {
      if (press !== latest) return;
      page = router.currentRoute.value.fullPath;
      asking.value = true;
    }, 500);
    const there = await Api.Service.WhoIsAt(target.server).finally(() => clearTimeout(slow));
    if (press !== latest) return;
    asking.value = false;
    // They did not wait for it, and are not to be taken away from what they did
    // instead.
    if (page && page !== router.currentRoute.value.fullPath) return;

    const why = there.removed
      ? "unknown"
      : !there.answers
        ? "unreachable"
        : // Where it names nobody, it is for whoever is signed in there.
          !there.who || (target.who && there.who !== target.who)
          ? "signedOut"
          : undefined;
    const losing = unfinished();

    if (why || losing.length) question.value = { target, why, losing };
    else await go(target, press);
  }

  /*
   * Changed to on the sign-in page, as choosing one from the list is, so that
   * nothing of this one stays on screen; and passed straight through where the
   * session there still holds.
   */
  async function go(target: Notify.Target, press: number) {
    // While its server is still the one being asked.
    if (inCall()) await call.leaveAll();
    if (press !== latest) return;
    const change = async () => {
      await use(target.server);
      await router.push(
        localeRoute({
          name: "signin",
          query: { next: router.resolve(conversation(target)).fullPath },
        }),
      );
      // Out of reach, it is not whoever was at the baraza before.
      const { who } = await Api.Service.SessionHere(false);
      await refresh(who || "nobody");
    };
    const changed = change();
    changing = changed.catch(() => {});
    await changed;
    if (press !== latest || !user.value) return;
    if (target.who && user.value.address !== target.who) return;
    await router.push(conversation(target));
  }

  /** Somebody said yes to what was asked. */
  async function answer() {
    const asked = question.value;
    const press = latest;
    question.value = null;
    if (!asked) return;
    if (asked.why === "unreachable") await open(asked.target);
    else if (asked.why === "unknown") {
      if (inCall()) await call.leaveAll();
      if (press === latest) await router.push(localeRoute({ name: "servers" }));
    } else await go(asked.target, press);
  }

  onMounted(() => {
    async function pressed() {
      // Handed over once, so asking when nothing was pressed is harmless.
      const target = await Notify.Service.Opening();
      if (target?.room) await open(target);
    }
    onBeforeUnmount(Events.On(menuEvents.openConversation, () => void pressed()));
    // One may have been pressed before the page was there to hear of it.
    void pressed();
  });

  return { question, answer, asking };
}
