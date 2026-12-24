import { attachmentCache, forgetAttachments } from "~/lib/attachmentCache";

/**
 * Whose the attachments kept for reading offline are.
 *
 * They are one person's conversations, and reached by address a kept file is
 * given to whoever asks. So what is kept goes when that person does, and is
 * gone before anybody else is shown a page.
 */

const ownerKey = "baraza.attachments.owner";

/** Drops what is kept, whoever's it is. */
export async function dropKept(): Promise<void> {
  // Absent where the page is not on a secure address, and so is the worker.
  if (!("caches" in window)) return;
  // The worker as well, which may have a file on its way that it would keep.
  void navigator.serviceWorker
    ?.getRegistration()
    .then((registration) => registration?.active?.postMessage({ type: forgetAttachments }))
    .catch(() => {});
  // Nobody's from here on, so that being cut short leaves them to be dropped
  // by whoever signs in next.
  localStorage.removeItem(ownerKey);
  await caches.delete(attachmentCache);
}

/** Leaves what is kept to the person whose it is, and to nobody else. */
export async function keepOnlyFor(userId: string): Promise<void> {
  try {
    if (localStorage.getItem(ownerKey) === userId) return;
    await dropKept();
    localStorage.setItem(ownerKey, userId);
  } catch {
    // No storage to read or write, and so nobody is remembered: asked again
    // at the next page. Not a reason to keep somebody from this one.
  }
}
