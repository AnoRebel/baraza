import type { FileGroup, FilePage, SharedFile } from "@baraza/types";
import { isApiError } from "@baraza/types";

/** Whether the server said that there is nothing here for this reader. */
function isRefusal(cause: unknown): boolean {
  return isApiError(cause) && (cause.code === "forbidden" || cause.code === "not-found");
}

/**
 * A list of files the server keeps, read a page at a time, newest first unless
 * another order is asked for.
 *
 * Starts reading at once, and starts over when the path, the order or the type
 * changes.
 */
export function useFiles<Page extends FilePage = FilePage>(path: Ref<string>, sort?: Ref<string>) {
  const api = useApi();

  const files = ref([]) as Ref<Page["files"]>;
  /** The last page read, for what it says besides its files. */
  const latest = ref(null) as Ref<Page | null>;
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
  /** Messages and files known to have gone, which an answer already on its way may still list. */
  const gone = new Set<string>();

  /** Files that were deleted, wherever on the page that became known. */
  const { groups: removed } = useRemovedFiles();

  const present = (file: SharedFile) =>
    !gone.has(file.eventId) && !gone.has(file.id) && !removed.has(file.id);
  watch(removed, () => (files.value = files.value.filter(present)));

  /** Reads from a place in the list, for as many pages as hold this many files. */
  async function ask(
    after: string,
    take: (page: Pick<Page, "files" | "next">) => void,
    atLeast = 1,
  ) {
    const current = ++asked;
    loading.value = true;
    failure.value = null;
    refused.value = false;
    try {
      const read: Pick<Page, "files" | "next"> = { files: [], next: after };
      do {
        const query = new URLSearchParams();
        if (group.value) query.set("type", group.value);
        if (sort) query.set("sort", sort.value);
        if (read.next) query.set("after", read.next);
        const start = path.value.includes("?") ? "&" : "?";
        const page = await api.get<Page>(`${path.value}${start}${query}`);
        if (current !== asked) return;
        read.files.push(...page.files);
        read.next = page.next;
        latest.value = page;
      } while (read.next && read.files.length < atLeast);
      take(read);
      files.value = files.value.filter(present);
    } catch (cause) {
      if (current !== asked) return;
      failure.value = cause instanceof Error ? cause.message : String(cause);
      refused.value = isRefusal(cause);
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

  /**
   * Reads again as far as was read before, for when any of it may have
   * changed. What was there stays until the answer, so that nobody loses their
   * place, nor the file they are looking at.
   */
  function reread() {
    gone.clear();
    return ask(
      "",
      (page) => {
        files.value = page.files;
        readTo(page.next);
      },
      files.value.length,
    );
  }

  /**
   * Whether a file is still there, taking what the server now says of it.
   * Undefined when the server could not be asked, or would not say.
   */
  async function has({ id }: SharedFile): Promise<boolean | undefined> {
    try {
      const now = await api.get<SharedFile>(`${path.value}/${id}`);
      files.value = files.value.map((file) => (file.id === id ? now : file));
      return true;
    } catch (cause) {
      return isRefusal(cause) ? false : undefined;
    }
  }

  /** Starts over. */
  function reload() {
    gone.clear();
    files.value = [];
    next = "";
    done.value = false;
    return refresh();
  }

  /** Leaves out a file that has gone, or all those of a message that has. */
  function forget(id: string) {
    gone.add(id);
    files.value = files.value.filter(present);
  }

  // At once, so nothing of the last list is taken for this one's.
  watch([path, group, () => sort?.value], () => void reload(), { immediate: true, flush: "sync" });

  return {
    files,
    latest,
    group,
    loading,
    failure,
    refused,
    done,
    more,
    refresh,
    reread,
    has,
    forget,
  };
}
