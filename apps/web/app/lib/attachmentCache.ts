/** Where the service worker keeps attachments, for whatever has to clear it. */
export const attachmentCache = "baraza-attachments-2";

/**
 * Names it had before.
 *
 * The first is from before the rename to Baraza. The second kept the cover of
 * a sensitive photo and the photo itself as one, and which of the two an entry
 * holds cannot be told.
 */
export const formerAttachmentCaches = ["tdc-attachments", "baraza-attachments"];

/** What a page tells the service worker when the person they were kept for has gone. */
export const forgetAttachments = "FORGET_ATTACHMENTS";

/** And what it tells it, with an `id`, when one of them was deleted. */
export const forgetAttachment = "FORGET_ATTACHMENT";

/** Which attachment an address is of, whether of the file or of its preview. */
export const attachmentAt = (address: string) =>
  new URL(address).pathname.match(/^\/api\/attachments\/([^/]+)/)?.[1];

/** Drops everything kept of one attachment: the file, its preview, and its cover. */
export async function dropAttachment(id: string): Promise<void> {
  // Asked first, since opening one that is not there would make it.
  if (!(await caches.has(attachmentCache))) return;
  const cache = await caches.open(attachmentCache);
  const kept = await cache.keys();
  await Promise.all(
    kept.filter(({ url }) => attachmentAt(url) === id).map((request) => cache.delete(request)),
  );
}

/**
 * Where the picture behind somebody's own chats is served, which is kept with
 * their attachments: as private, and gone when they are.
 */
export const chatPictures = "/api/me/chat-background/";

/** Drops every such picture but the one in use, given by its path, or empty for none. */
export async function dropChatPicturesBut(inUse: string): Promise<void> {
  if (!(await caches.has(attachmentCache))) return;
  const cache = await caches.open(attachmentCache);
  const gone = (await cache.keys()).filter(({ url }) => {
    const { pathname } = new URL(url);
    return pathname.startsWith(chatPictures) && pathname !== inUse;
  });
  await Promise.all(gone.map((request) => cache.delete(request)));
}
