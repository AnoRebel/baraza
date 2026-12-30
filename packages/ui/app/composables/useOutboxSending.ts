import { createGlobalState, useEventListener, useOnline } from "@vueuse/core";
import { computed, watch } from "vue";

import type { Queued } from "#layers/ui/app/lib/outbox";

/** How long until what waits is tried again: at first, and at most. */
const soonest = 30_000;
const latest = 600_000;

/**
 * The one place that sends what waits, whichever page is open.
 *
 * Tried when the browser is online again, when the live connection is back, and
 * after a pause that grows each time nothing went: neither of those two comes
 * where the server alone had trouble, or on a page without a live connection.
 *
 * Trying twice costs nothing where the server knows a message by its token. For
 * what goes to another baraza, see useOutbox.
 */
export const useOutboxSending = createGlobalState(() => {
  const outbox = useOutbox();
  const rooms = useRooms();
  const online = useOnline();

  let pause = soonest;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let running: Promise<void> | undefined;
  let asked = false;

  /** Sends what waits, with what is added to it meanwhile. */
  function send(): Promise<void> {
    asked = true;
    return (running ??= run().finally(() => (running = undefined)));
  }

  async function run() {
    while (asked) {
      asked = false;
      if (outbox.waits.value && (await outbox.flush(sendOne))) pause = soonest;
    }
    plan();
  }

  async function sendOne({ roomId, body, clientToken, attachmentIds, remote }: Queued) {
    // What another baraza took comes back from there.
    if (remote) return void (await rooms.sendRemote(roomId, body, attachmentIds));
    const sent = await rooms.send(roomId, body, clientToken, attachmentIds);
    // For whichever page shows that conversation.
    window.dispatchEvent(new CustomEvent("baraza:sent", { detail: { roomId, sent } }));
  }

  const due = computed(() => online.value && outbox.waits.value);

  function plan() {
    clearTimeout(timer);
    if (!due.value) return;
    timer = setTimeout(() => {
      pause = Math.min(pause * 2, latest);
      void send();
    }, pause);
  }

  watch(
    due,
    () => {
      pause = soonest;
      plan();
    },
    { immediate: true },
  );
  useEventListener(window, ["online", "baraza:connected"], () => void send());

  return { send };
});
