import type { Attachment, SharedFile } from "@baraza/types";
import { createGlobalState } from "@vueuse/core";

/**
 * Files copied here from another baraza since their messages were read.
 *
 * Opening one is what copies it, wherever it was opened from, and nothing
 * tells the messages that share it: until they are read again they still say
 * that it is elsewhere and has no preview.
 */
export const useCopiedFiles = createGlobalState(() => {
  const api = useApi();
  const copies = reactive(new Map<string, Pick<Attachment, "held" | "previewUrl">>());

  /** Asks what the server has of a file, once it has been opened here. */
  async function opened(roomId: string, { id, held }: Attachment) {
    if (held !== false || copies.has(id)) return;
    try {
      const now = await api.get<SharedFile>(`/api/rooms/${roomId}/files/${id}`);
      if (now.held !== false) copies.set(id, { held: now.held, previewUrl: now.previewUrl });
    } catch {
      // It goes on offering itself, and is opened from here the next time.
    }
  }

  /** A file as it now stands. */
  function asCopied<T extends Attachment>(file: T): T {
    return file.held === false ? { ...file, ...copies.get(file.id) } : file;
  }

  return { opened, asCopied };
});
