import { dropKept } from "~/lib/keptAttachments";

/**
 * Drops the attachments kept for reading offline once nobody is signed in,
 * whether they left or their session ended. Somebody else signing in is met by
 * the sign-in middleware, before they are shown anything.
 */
export default defineNuxtPlugin(() => {
  const { ready, signedIn } = useAuth();
  watch([ready, signedIn], () => {
    if (ready.value && !signedIn.value) void dropKept().catch(() => {});
  });
});
