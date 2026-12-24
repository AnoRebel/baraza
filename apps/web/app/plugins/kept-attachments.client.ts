import { attachmentCache } from "~/lib/attachmentCache";

/**
 * Drops the attachments kept for reading offline when nobody is signed in
 * any more, whether they left or their session ended.
 *
 * They are that person's conversations, and the next person at this browser is
 * not them. Reached by address, a kept file is given to whoever asks.
 */
export default defineNuxtPlugin(() => {
  const { ready, signedIn } = useAuth();
  watch([ready, signedIn], () => {
    // Absent where the page is not on a secure address, and so is the worker.
    if (ready.value && !signedIn.value && "caches" in window)
      void caches.delete(attachmentCache).catch(() => {});
  });
});
