/**
 * How a client whose webview does not hold the session has files loaded.
 *
 * Apart from the media base, which is the server's own address and is also what
 * goes into links given to other people. Not provided on the web, where that
 * address is the one to load from.
 */
export type MediaAddress = (path: string) => string;

export const mediaAddressKey = Symbol("baraza.mediaAddress") as InjectionKey<MediaAddress>;

/**
 * Turns a server-relative media path into one the browser can fetch.
 *
 * The API returns paths rather than absolute URLs, because a server does not
 * reliably know the address a client reached it on — behind a proxy the Host
 * header is whatever the proxy says. That is right for the server and wrong for
 * an <img src>, which resolves a relative path against the page's own origin.
 * In production those are the same host and it works by accident; in
 * development the app is on one port and the API on another, and every image
 * would 404 against the dev server.
 */
export function useMediaUrl() {
  // On the web this is the configured base: empty in production, so paths stay
  // relative to the page.
  const base = useMediaBase();
  const addressOf = inject(mediaAddressKey, (path: string) => `${base}${path}`);

  return function mediaUrl(path: string | undefined): string {
    if (!path) return "";
    // Already absolute — a presigned object-store URL, for instance.
    if (/^https?:\/\//i.test(path)) return path;
    return addressOf(path);
  };
}
