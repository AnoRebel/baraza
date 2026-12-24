import { createGlobalState, useLocalStorage } from "@vueuse/core";
import { computed, reactive } from "vue";

const choices = ["always", "not-mobile", "never"] as const;
export type MediaLoading = (typeof choices)[number];

const known = (value: unknown): MediaLoading | null =>
  choices.find((choice) => choice === value) ?? null;

/**
 * Whether a conversation's photos and media may download by themselves.
 *
 * Asked by every place that draws them, before anything is requested. Kept on
 * this device rather than the account, since a phone and a laptop are often on
 * connections that cost differently.
 */
export const useMediaLoading = createGlobalState(() => {
  const { metered } = useConnection();

  // Not written until somebody chooses, so that a later default reaches
  // everybody who never did.
  const stored = useLocalStorage<string>("baraza.media.loading", "not-mobile", {
    writeDefaults: false,
  });
  const storedRooms = useLocalStorage<Record<string, string>>(
    "baraza.media.loading.rooms",
    {},
    { writeDefaults: false },
  );
  /** What was asked for one at a time, by attachment ID or link. */
  const allowed = reactive(new Set<string>());

  const choice = computed<MediaLoading>({
    get: () => known(stored.value) ?? "not-mobile",
    set: (value) => (stored.value = value),
  });

  /** What a conversation has of its own, or null where it uses the setting. */
  function forRoom(roomId: string): MediaLoading | null {
    return known(storedRooms.value?.[roomId]);
  }

  function setForRoom(roomId: string, own: MediaLoading | null) {
    // Only what can be read back: whatever else is stored under this name,
    // even something that is not a list of conversations, is dropped here.
    const rooms = Object.entries(storedRooms.value ?? {}).filter(
      ([id, value]) => id !== roomId && known(value),
    );
    storedRooms.value = Object.fromEntries(own ? [...rooms, [roomId, own]] : rooms);
  }

  function mayLoad(roomId: string | undefined, key: string): boolean {
    if (allowed.has(key)) return true;
    const applies = (roomId && forRoom(roomId)) || choice.value;
    return applies === "always" || (applies === "not-mobile" && !metered.value);
  }

  /** Lets one through, for somebody who asked for it, until the page is reloaded. */
  function allow(key: string) {
    allowed.add(key);
  }

  return { choice, forRoom, setForRoom, mayLoad, allow };
});
