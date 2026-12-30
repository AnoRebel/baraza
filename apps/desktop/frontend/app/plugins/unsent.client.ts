import { Events } from "@wailsio/runtime";

import { unsentRepliesKey } from "#layers/ui/app/composables/useUnsentReplies";
import * as Api from "#bindings/api";

import { menuEvents } from "~/lib/menu-events";

/**
 * Gives message boxes the replies that were typed in a notification and not
 * sent. Go keeps them, since it sends them, with the window closed or not.
 */
export default defineNuxtPlugin({
  name: "baraza:unsent",
  setup(nuxtApp) {
    const changed = ref(0);
    Events.On(menuEvents.replyNotSent, () => changed.value++);

    nuxtApp.vueApp.provide(unsentRepliesKey, {
      of: async (who, roomId, threadRoot) =>
        (await Api.Service.UnsentReplies(who, roomId, threadRoot ?? "")) ?? [],
      letGo: (tokens) => Api.Service.LetGoOfReplies(tokens),
      changed,
    });
  },
});
