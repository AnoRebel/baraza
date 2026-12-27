import { dropKept, dropOne } from "~/lib/keptAttachments";

/**
 * Drops the attachments kept for reading offline once nobody is signed in,
 * whether they left or their session ended. Somebody else signing in is met by
 * the sign-in middleware, before they are shown anything.
 *
 * And one that was deleted, once this page hears of it.
 */
export default defineNuxtPlugin(() => {
  const { ready, signedIn } = useAuth();
  watch([ready, signedIn], () => {
    if (ready.value && !signedIn.value) void dropKept().catch(() => {});
  });
  useEventListener(window, "baraza:file-removed", (event: CustomEvent<string>) => {
    void dropOne(event.detail).catch(() => {});
  });
});
