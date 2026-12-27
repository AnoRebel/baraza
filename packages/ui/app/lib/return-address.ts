/**
 * Where to send somebody once they are signed in, from an address's `next`.
 *
 * Only a page of this application: anybody can write a link to the sign-in
 * page, and one that carried on to another site would send people there from a
 * page they trust. The server holds sign-ins through a provider to the same.
 *
 * Asked of the browser's own parser, since it is the browser that would follow
 * it: "//host", "/\host" and a tab between the slashes are all another site.
 */
export function returnAddress(next: unknown): string | undefined {
  if (typeof next !== "string" || !next.startsWith("/")) return undefined;

  const here = "http://here.invalid";
  if (!URL.canParse(next, here)) return undefined;
  const { origin, pathname } = new URL(next, here);
  return origin === here && !pathname.startsWith("//") ? next : undefined;
}
