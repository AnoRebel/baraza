import { forgetStored, readStored } from "./stored";

/**
 * Where one person's drafts are kept in the browser: by their full address, as
 * a browser is shared, and so is the desktop app between servers. Without one,
 * where they were kept before that.
 */
export const draftsKey = (address?: string) =>
  address ? `baraza.drafts/${address}` : "baraza.drafts";

/** Those the browser had no room for, by the same key, until it is closed. */
export const unstored = new Map<string, Record<string, string>>();

/** The keys that were dropped, in order, for words that come back later. */
export const dropped: string[] = [];

export const draftsAt = (key: string) =>
  unstored.get(key) ?? readStored<Record<string, string>>(key);

/** Says whether they will still be there after a reload. */
export function storeDrafts(key: string, drafts: Record<string, string>): boolean {
  try {
    localStorage.setItem(key, JSON.stringify(drafts));
    unstored.delete(key);
    return true;
  } catch {
    // Full, or a private window. They still work for this session.
    unstored.set(key, drafts);
    return false;
  }
}

/** Brings one key's under another. Where both have one, the other's is newer. */
export function moveDrafts(from: string, to: string) {
  const moved = draftsAt(from);
  const stored = !Object.keys(moved).length || storeDrafts(to, { ...moved, ...draftsAt(to) });
  unstored.delete(from);
  // Otherwise that is the only copy that lasts.
  if (stored) forgetStored(from);
}

export function dropDrafts(key: string) {
  dropped.push(key);
  unstored.delete(key);
  forgetStored(key);
}
