import type { Attachment, FileMarked, Message } from "@baraza/types";
import { createGlobalState } from "@vueuse/core";
import { amendLastSeen } from "#layers/ui/app/lib/lastseen-store";

type Mark = Pick<Attachment, "sensitive" | "sensitiveSource">;

/**
 * Files marked sensitive, or no longer so, since this page was opened.
 *
 * Asked wherever a file is drawn, in place of what the message or the list it
 * came with says, so that a photo is covered everywhere at once and an answer
 * already on its way does not uncover it.
 */
export const useSensitiveMarks = createGlobalState(() => {
  const marks = reactive(new Map<string, Mark>());

  function note({ eventId, attachmentId, sensitive, sensitiveSource }: FileMarked) {
    const mark = { sensitive, sensitiveSource: sensitiveSource || undefined };
    marks.set(attachmentId, mark);

    amendLastSeen((message) =>
      message.id === eventId && message.attachments
        ? {
            ...message,
            attachments: message.attachments.map((attachment) =>
              attachment.id === attachmentId ? { ...attachment, ...mark } : attachment,
            ),
          }
        : message,
    );
  }

  /** What is known of one file's mark. */
  function markOf(attachment: Attachment): Mark {
    return marks.get(attachment.id) ?? attachment;
  }

  /**
   * Forgets which files may be shown, once the connection that would say
   * otherwise is lost: one of them may be marked again with nobody here told.
   */
  function doubt() {
    for (const [id, { sensitive }] of marks) if (!sensitive) marks.delete(id);
  }

  return { note, markOf, doubt };
});
