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
