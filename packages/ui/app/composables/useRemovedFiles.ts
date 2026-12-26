import type { FileGroup, FileRemoved, Message } from "@baraza/types";
import { createGlobalState } from "@vueuse/core";
import { amendLastSeen } from "#layers/ui/app/lib/lastseen-store";
import { withoutRemoved } from "#layers/ui/app/lib/timeline";

/**
 * Files deleted since this page was opened, by whoever deleted them here or as
 * the server tells of them.
 *
 * Asked by everything that draws files rather than taken out of each list: a
 * message or a page of files asked for before the deletion may be answered
 * after it, and still have the file.
 */
export const useRemovedFiles = createGlobalState(() => {
  /** What each one was, by attachment ID. */
  const groups = reactive(new Map<string, FileGroup>());

  function note({ eventId, attachmentId, group }: FileRemoved) {
    // Whoever deletes a file is told of it like everybody else.
    if (groups.has(attachmentId)) return;
    groups.set(attachmentId, group);

    amendLastSeen((message) =>
      message.id === eventId ? withoutRemoved(message, groups) : message,
    );
    // For an application that keeps files on the device: see the web client's
    // kept-attachments plugin.
    if (!import.meta.server) {
      window.dispatchEvent(new CustomEvent("baraza:file-removed", { detail: attachmentId }));
    }
  }

  return { groups, note };
});
