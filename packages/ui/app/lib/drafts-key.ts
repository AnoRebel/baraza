/**
 * Where one person's drafts are kept in the browser: by their full address, as
 * a browser is shared, and so is the desktop app between servers. Without one,
 * where they were kept before that.
 */
export const draftsKey = (address?: string) =>
  address ? `baraza.drafts/${address}` : "baraza.drafts";
