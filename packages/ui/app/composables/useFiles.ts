import type { FileGroup, FilePage, SharedFile } from "@baraza/types";
import { isApiError } from "@baraza/types";

/**
 * A list of files the server keeps, read a page at a time, newest first.
 *
 * Starts reading at once, and starts over when the path or the type changes.
 */
export function useFiles(path: Ref<string>) {
  const api = useApi();

  const files = ref<SharedFile[]>([]);
  /** The type shown, or all of them. */
  const group = ref<FileGroup | null>(null);
  const loading = ref(false);
  /** What the server or the network said, when the last request failed. */
  const failure = ref<string | null>(null);
  /** Whether it failed because the list is not this reader's to see, or no longer is. */
  const refused = ref(false);
  /** Whether everything there is has been read. */
  const done = ref(false);

  let next = "";
  // Counts requests, so that an answer overtaken by another request is dropped.
  let asked = 0;
  /** Messages known to have gone, which an answer already on its way may still list. */
  const gone = new Set<string>();

  async function ask(after: string, take: (page: FilePage) => void) {
    const current = ++asked;
    loading.value = true;
    failure.value = null;
    refused.value = false;
    try {
      const query = new URLSearchParams();
      if (group.value) query.set("type", group.value);
      if (after) query.set("after", after);
      const page = await api.get<FilePage>(`${path.value}?${query}`);
      if (current !== asked) return;
      take(page);
      files.value = files.value.filter(({ eventId }) => !gone.has(eventId));
    } catch (cause) {
      if (current !== asked) return;
      failure.value = cause instanceof Error ? cause.message : String(cause);
      refused.value =
        isApiError(cause) && (cause.code === "forbidden" || cause.code === "not-found");
      if (refused.value) files.value = [];
    } finally {
      if (current === asked) loading.value = false;
    }
  }

  function readTo(cursor: string) {
    next = cursor;
    done.value = !cursor;
  }

  /** Reads the next page, if there is one. */
  async function more() {
    if (loading.value || done.value) return;
    await ask(next, (page) => {
      files.value = [...files.value, ...page.files];
      readTo(page.next);
    });
  }

  /**
   * Reads the newest page again and joins what was already read to the end of
   * it, so that somebody further down keeps their place. When the two do not
   * meet, the list starts over.
   */
  function refresh() {
    return ask("", (page) => {
      const last = page.files.at(-1)?.id;
      const meets = files.value.findIndex(({ id }) => id === last);
      if (page.next && meets >= 0) {
        files.value = [...page.files, ...files.value.slice(meets + 1)];
      } else {
        files.value = page.files;
        readTo(page.next);
      }
    });
  }

  /** Starts over. */
  function reload() {
    files.value = [];
    next = "";
    done.value = false;
    return refresh();
  }

  /** Leaves out the files of a message that has gone. */
  function forget(eventId: string) {
    gone.add(eventId);
    files.value = files.value.filter((file) => file.eventId !== eventId);
  }

  // At once, so nothing of the last list is taken for this one's.
  watch([path, group], () => void reload(), { immediate: true, flush: "sync" });

  return { files, group, loading, failure, refused, done, more, reload, refresh, forget };
}
