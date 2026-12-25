import type { SharedFile } from "@baraza/types";

/**
 * Files picked out of a list to be deleted together. Starts over when what the
 * list shows changes: what is no longer on the screen is not deleted from it.
 */
export function useFileSelection<File extends SharedFile>(files: Ref<File[]>, shown: Ref[]) {
  /** By ID. */
  const selected = ref(new Set<string>());
  const chosen = computed(() =>
    files.value.filter((file) => file.mayDelete && selected.value.has(file.id)),
  );
  watch(shown, () => (selected.value = new Set()));

  function choose({ id }: SharedFile, on: boolean) {
    const next = new Set(selected.value);
    if (on) next.add(id);
    else next.delete(id);
    selected.value = next;
  }

  return { selected, chosen, choose };
}
