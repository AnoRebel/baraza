import { outboxKey } from "#layers/ui/app/composables/useOutbox";

/**
 * Restores messages that were waiting when the application last closed.
 *
 * A plugin rather than a page hook: the queue belongs to the session, not to a
 * conversation. Somebody who composed a message on a train, closed the tab and
 * came back still wrote that message, and it should still be waiting.
 */
export default defineNuxtPlugin((nuxt) => {
  const outbox = useOutbox();
  outbox.restore();
  // Sent, refused or deleted in another window: this one must not bring it back.
  window.addEventListener("storage", ({ key }) => {
    if (key === outboxKey) outbox.refresh();
  });

  // What sends it is loaded with a conversation, or here once something waits.
  const load = () =>
    import("#layers/ui/app/composables/useOutboxSending").then(
      ({ useOutboxSending }) => void nuxt.runWithContext(useOutboxSending),
      () => window.addEventListener("online", load, { once: true }),
    );
  watch(outbox.waits, (waits) => waits && void load(), { immediate: true });
});
