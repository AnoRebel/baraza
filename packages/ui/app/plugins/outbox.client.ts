import { outboxKey } from "#layers/ui/app/composables/useOutbox";

/**
 * Restores messages that were waiting when the application last closed.
 *
 * A plugin rather than a page hook: the queue belongs to the session, not to a
 * conversation. Somebody who composed a message on a train, closed the tab and
 * came back still wrote that message, and it should still be waiting.
 */
export default defineNuxtPlugin(() => {
  const outbox = useOutbox();
  outbox.restore();
  // Sent, refused or deleted in another window: this one must not bring it back.
  window.addEventListener("storage", ({ key }) => {
    if (key === outboxKey) outbox.restore();
  });
});
