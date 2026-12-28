/*
 * What a scanned code, or a pasted link, leads to.
 *
 * Whoever made it is not known, so only links exactly as this application makes
 * them are read. Anything else is text, to be shown and never opened.
 */

import { usernameProblem } from "#layers/ui/app/lib/names";

/** `url` is the link as a browser reads it, checked to be one of ours. */
export type Scanned =
  | { kind: "person"; host: string; url: string; username: string }
  | { kind: "channel"; host: string; url: string; roomId: string }
  | { kind: "invitation"; host: string; url: string; secret: string }
  | { kind: "baraza"; host: string; url: string }
  | { kind: "other"; text: string };

/** Longer than any link of ours. */
const LONGEST = 500;
const HERE = /^(localhost|127\.0\.0\.1|\[::1\])$/;

/**
 * Reads what a code holds: https only, or http on this computer.
 *
 * A bare address may be anybody's: it is a baraza once its `/api/server` has
 * answered as one.
 */
export function readScanned(text: string): Scanned {
  const other: Scanned = { kind: "other", text };
  const link = text.length > LONGEST ? "" : text.trim();
  // Before the browser reads it: it would mend slashes, drop line breaks and
  // take what is before an @ for a name.
  if (!/^https?:\/\/[^\s\\@?#/][^\s\\@?#]*$/i.test(link) || !URL.canParse(link)) return other;
  const { protocol, hostname, host, href, pathname } = new URL(link);
  if (protocol === "http:" && !HERE.test(hostname)) return other;
  // A path the browser had to shorten was not one of ours.
  if (/\/(\.|%2e)/i.test(link)) return other;
  if (pathname === "/") return { kind: "baraza", host, url: href };

  const [, page, last = ""] = /^\/(u|rooms|invite)\/([^/]+)$/.exec(pathname) ?? [];
  const of = { host, url: href };
  if (page === "u" && !usernameProblem(last)) return { kind: "person", ...of, username: last };
  if (page === "rooms" && /^[\da-f]{8}(-[\da-f]{4}){3}-[\da-f]{12}$/i.test(last))
    return { kind: "channel", ...of, roomId: last };
  if (page === "invite" && /^[\w-]{43}$/.test(last))
    return { kind: "invitation", ...of, secret: last };
  return other;
}
