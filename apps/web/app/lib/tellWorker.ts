import type { ToWorker } from "~/lib/keptReplies";

/**
 * Tells the service worker something, once there is one. One that waits to take
 * over is told too: it may do so when no page is open to tell it again.
 */
export function tellWorker(message: ToWorker | { type: string; id?: string }) {
  void navigator.serviceWorker?.ready.then(({ active, waiting }) => {
    active?.postMessage(message);
    waiting?.postMessage(message);
  });
}
