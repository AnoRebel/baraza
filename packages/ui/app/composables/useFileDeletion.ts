import type { Attachment } from "@baraza/types";
import { Trash2 } from "lucide-vue-next";
import type { MenuItem } from "#layers/ui/app/components/ContextMenu.vue";
import { groupOf } from "#layers/ui/app/lib/files";

/**
 * Deleting files from the messages of a conversation: who is offered it, and
 * which file they are being asked about.
 */
export function useFileDeletion() {
  const { can } = useAuth();
  const { covered } = useSensitiveMedia();
  const { $ts } = useI18n();

  /** What DeleteFileDialog is asking about, if anything. */
  const asking = ref<{ eventId: string; file: Attachment; covered: boolean } | null>(null);

  /**
   * Whether to offer it on a message. The server decides again, and also lets
   * somebody who moderates this one conversation, which is not known here: the
   * list of its files offers it to them.
   */
  const mayDelete = (mine: boolean) => mine || can("message.delete.any");

  function ask(eventId: string, file: Attachment, isCovered = false) {
    asking.value = { eventId, file, covered: isCovered };
  }

  /** One item for each file, named only where a name tells it from the others. */
  function menuItems(
    message: { id: string; attachments?: Attachment[] },
    mine: boolean,
  ): MenuItem[] {
    if (!mayDelete(mine)) return [];
    const files = message.attachments ?? [];
    const label = (file: Attachment, index: number) => {
      if (files.length === 1) return $ts(`files.delete.${groupOf(file)}`);
      const alone = files.filter(({ filename }) => filename === file.filename).length === 1;
      return alone && !covered(file)
        ? $ts("files.deleteNamed", { name: file.filename })
        : $ts("files.deleteNumbered", { index: index + 1, total: files.length });
    };
    return files.map((file, index) => ({
      label: label(file, index),
      icon: Trash2,
      destructive: true,
      action: () => ask(message.id, file, covered(file)),
    }));
  }

  /** Puts the keyboard on what took the file's place, when it was on the file. */
  async function done() {
    const eventId = asking.value?.eventId;
    asking.value = null;
    await nextTick();
    if (!eventId || document.activeElement !== document.body) return;
    // The last, which is the thread's where the message is in both.
    [
      ...document.querySelectorAll<HTMLElement>(
        `[data-message-id="${CSS.escape(eventId)}"] [data-file-removed]`,
      ),
    ]
      .at(-1)
      ?.focus();
  }

  return { asking, mayDelete, ask, menuItems, done };
}
