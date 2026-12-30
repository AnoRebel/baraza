/** What the browser keeps under a key, or an empty object. */
export function readStored<T extends object>(key: string): T {
  try {
    // Nothing there reads as null, which becomes an empty object too.
    return Object(JSON.parse(localStorage.getItem(key)!));
  } catch {
    // Unreadable, or refused.
    return {} as T;
  }
}

export function forgetStored(...keys: string[]) {
  try {
    for (const key of keys) localStorage.removeItem(key);
  } catch {
    // Refused, and then nothing was kept either.
  }
}
