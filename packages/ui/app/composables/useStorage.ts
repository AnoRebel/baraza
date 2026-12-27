import type { StoragePlace, StorageRow, StorageUsed } from "@baraza/types";
import { isApiError } from "@baraza/types";

export type StorageBy = "conversation" | "person";

/** What to call a conversation, or a person, in a list of what is stored. */
export function useStorageName() {
  const { $ts } = useI18n();
  return function nameOfPlace({ name, kind, people }: StoragePlace): string {
    if (kind === "direct") return people?.join(", ") || $ts("nav.directMessages");
    return kind === "channel" ? `#${name}` : (name ?? "");
  };
}

/**
 * What a server's files take, by conversation or by person, largest first.
 * Read a page at a time, and from the start when the other is asked for.
 */
export function useStorage(by: Ref<StorageBy>) {
  const api = useApi();

  const rows = ref<StorageRow[]>([]);
  const latest = ref<StorageUsed | null>(null);
  const loading = ref(false);
  const failure = ref<string | null>(null);
  /** The permission this reader lacks, where that is what went wrong. */
  const lacking = ref<string | null>(null);

  // Counts requests, so that an answer overtaken by another is dropped.
  let asked = 0;
  /** Where the next page starts. */
  let next = 0;
  async function read(offset: number) {
    const current = ++asked;
    loading.value = true;
    failure.value = null;
    lacking.value = null;
    try {
      const page = await api.get<StorageUsed>(`/api/admin/storage?by=${by.value}&offset=${offset}`);
      if (current !== asked) return;
      latest.value = page;
      // One that has moved down since the last page is not listed twice.
      const known = new Set(offset ? rows.value.map(({ id }) => id) : []);
      rows.value = [...(offset ? rows.value : []), ...page.rows.filter(({ id }) => !known.has(id))];
      next = offset + page.rows.length;
    } catch (cause) {
      if (current !== asked) return;
      failure.value = cause instanceof Error ? cause.message : String(cause);
      lacking.value = isApiError(cause) ? (cause.requiredPermission ?? null) : null;
    } finally {
      if (current === asked) loading.value = false;
    }
  }

  /** Reads the next page, if there is one. */
  async function more() {
    if (!loading.value && latest.value?.more) await read(next);
  }
  /** Starts over, keeping what is there until the answer. */
  const reload = () => read(0);

  watch(
    by,
    () => {
      rows.value = [];
      void reload();
    },
    { immediate: true, flush: "sync" },
  );

  return { rows, latest, loading, failure, lacking, more, reload };
}
