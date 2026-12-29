import { Events } from "@wailsio/runtime";

import { liveSocketKey } from "#layers/ui/app/composables/useLiveSocket";
import * as Api from "#bindings/api";

import { shareLive } from "~/lib/live";

/**
 * Installs the desktop client's live socket, over the Go bridge.
 *
 * The webview cannot open an authenticated socket — the session is in the Go
 * client's jar, not here — so Go opens it and forwards each frame as an event.
 * This turns that into the small socket the shared connection expects; how the
 * one there is comes to be everybody's is in lib/live.ts.
 *
 * The event names match the Go side's constants; a mismatch would be a socket
 * that opens and is never heard from.
 */

// Kept in step with internal/api/live.go.
const frameEvent = "baraza:live:frame";
const openEvent = "baraza:live:open";
const closeEvent = "baraza:live:close";

export default defineNuxtPlugin({
  name: "baraza:live",
  enforce: "pre",
  setup(nuxtApp) {
    const user = useState<{ address: string } | null>("auth.user", () => null);
    const live = shareLive(
      {
        connect: () => Api.LiveBridge.Connect(),
        send: (message) => Api.LiveBridge.Send(message),
        close: () => Api.LiveBridge.Close(),
      },
      () => user.value?.address ?? "",
    );
    // Go emits a frame's text as the event's first datum. Wails delivers it
    // wrapped, so the payload is read off the event.
    Events.On(frameEvent, (event: { data?: unknown }) => {
      const data = Array.isArray(event.data) ? event.data[0] : event.data;
      if (typeof data === "string") live.frame(data);
    });
    Events.On(openEvent, live.opened);
    Events.On(closeEvent, live.closed);
    nuxtApp.vueApp.provide(liveSocketKey, live.openSocket);
  },
});
