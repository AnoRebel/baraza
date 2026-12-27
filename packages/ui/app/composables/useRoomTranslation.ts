/**
 * Translating one conversation automatically, for whatever offers it: a button
 * in the conversation's header, or a line in its menu on a phone.
 */
export function useRoomTranslation(roomId: MaybeRefOrGetter<string>) {
  const { $localeRoute: localeRoute } = useI18n();
  const translation = useTranslation();

  const offered = computed(() => translation.offered.value && Boolean(translation.overview.value));
  /** Whether a provider would work, so that there is something to turn on. */
  const available = translation.available;
  const on = computed(() => translation.autoFor(toValue(roomId)));
  const busy = ref(false);

  /** Turns it on or off, or goes to settings where there is no provider yet. */
  async function toggle() {
    if (!available.value) {
      await navigateTo({ ...localeRoute({ name: "settings" }), hash: "#translation" });
      return;
    }
    busy.value = true;
    try {
      await translation.setRoomAuto(toValue(roomId), !on.value);
    } catch {
      // Left as it was; what shows whether it is on still tells the truth.
    } finally {
      busy.value = false;
    }
  }

  return { offered, available, on, busy, toggle };
}
