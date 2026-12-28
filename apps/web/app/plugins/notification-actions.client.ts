import { unsentRepliesKey } from "#layers/ui/app/composables/useUnsentReplies";

import type { ToPage, Words } from "~/lib/keptReplies";
import { tellWorker } from "~/lib/tellWorker";

const actionWords = [
  "writeReply",
  "markRead",
  "replyNotSent",
  "openToTryAgain",
  "replyMaybeNotSent",
  "checkConversation",
  "signedOut",
] satisfies Array<keyof Words>;

/**
 * The page's part in acting on a notification, which the service worker does.
 *
 * It tells the worker who is here and what the buttons are called in their
 * language, goes where the worker asks, and gives message boxes back the
 * replies that were not sent. Reading those is loaded when there may be one.
 */
export default defineNuxtPlugin((nuxtApp) => {
  const { serviceWorker } = navigator;
  // Absent where the page is not on a secure address, and then nothing notifies.
  if (!serviceWorker) return;
  const { user } = useAuth();
  const { $ts, $getLocale } = useI18n();

  watch(
    [() => user.value?.id, () => $getLocale()],
    ([person]) => {
      if (!person) return;
      const words = Object.fromEntries(
        actionWords.map((key) => [key, $ts(`notification.actions.${key}`)]),
      );
      const reply = $ts("action.reply");
      tellWorker({
        type: "SIGNED_IN",
        person,
        // None where they could not be fetched, which leaves names in their place.
        words:
          reply === "action.reply" ? undefined : { ...words, reply, decline: $ts("calls.decline") },
      });
    },
    { immediate: true },
  );
  useEventListener(window, "baraza:signed-out", (event: CustomEvent<string>) =>
    tellWorker({ type: "SIGNED_OUT", person: event.detail }),
  );

  const changed = ref(0);
  // This window came to the front, so what waited for it can be given back.
  useEventListener(window, ["focus", "visibilitychange"], () => changed.value++);
  useEventListener(serviceWorker, "message", ({ data, ports }: MessageEvent<ToPage>) => {
    if (data.type === "REPLYING") changed.value++;
    if (data.type === "OPEN") {
      ports[0]!.postMessage(true);
      void navigateTo(data.path);
    }
  });

  const kept = () => import("~/lib/keptReplies");
  nuxtApp.vueApp.provide(unsentRepliesKey, {
    async of(_, room, thread) {
      // Another window may be the one in front, and the words go to one.
      if (!user.value || document.hidden) return [];
      // Asked for whenever a conversation is opened or come back to, and its
      // notifications have then done their work.
      if (document.hasFocus()) tellWorker({ type: "CONVERSATION_OPENED", room, thread });
      if (!(await caches.has("baraza-replies"))) return [];
      return (await kept()).waitingFor(user.value.id, room, thread, () => changed.value++);
    },
    letGo: async (tokens) => (await kept()).lettingGo(tokens),
    async alone(work) {
      // Loaded before anybody is kept waiting, and only where there is a need.
      return (await caches.has("baraza-replies")) ? (await kept()).alone(work) : work();
    },
    changed,
  });
});
