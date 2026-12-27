import { readFileSync } from "node:fs";

import { SESSION } from "../playwright.config";

/**
 * The founder's stored session, as a header for calling the API.
 *
 * Read rather than signed in for: one address has thirty sign-ins a quarter
 * hour, and the whole suite shares them.
 */
export function asFounder(): { Authorization: string } {
  const { cookies } = JSON.parse(readFileSync(SESSION, "utf8")) as {
    cookies: { name: string; value: string }[];
  };
  const session = cookies.find(({ name }) => name === "baraza_session");
  if (!session) throw new Error(`${SESSION} holds no session`);
  return { Authorization: `Bearer ${session.value}` };
}
