import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";

import {
  type Browser,
  type BrowserContext,
  type BrowserContextOptions,
  expect,
  request as playwrightRequest,
} from "@playwright/test";

import { SESSION } from "../playwright.config";
import { SEEN } from "./introductions";

/*
 * The other people in the checks, besides the founder.
 *
 * A server allows an address five registrations an hour and thirty sign-ins a
 * quarter hour, and the whole suite is one address. So there are few of them,
 * each is registered once, and each signs in once for the whole run: what they
 * were given is kept beside the founder's session and read from there by every
 * file, and by a worker started afresh after a failure.
 */

export const PASSWORD = "correct horse battery staple";
export type Person = "neighbour" | "mwanaidi-makame" | "keeper" | "sender" | "outsider";

const kept = join(dirname(SESSION), ".people.json");

export interface Session {
  token: string;
  headers: { Authorization: string };
}
const sessionWith = (token: string): Session => ({
  token,
  headers: { Authorization: `Bearer ${token}` },
});

function remembered(): Record<string, string> {
  try {
    return JSON.parse(readFileSync(kept, "utf8")) as Record<string, string>;
  } catch {
    return {};
  }
}

/** This person's session, made the first time anybody asks. */
export async function sessionOf(baseURL: string, username: Person): Promise<Session> {
  const outside = await playwrightRequest.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
  });
  try {
    const earlier = remembered()[username];
    if (earlier) {
      const session = sessionWith(earlier);
      const me = await outside.get("/api/me", { headers: session.headers });
      // Left by a run against another server, or ended since.
      if (me.ok() && (await me.json()).username === username) return session;
    }

    const data = { username, password: PASSWORD };
    let signedIn = await outside.post("/api/auth/signin", { data });
    // Registered only where there is nobody yet: being told that a name is
    // taken spends one of the five as well.
    if (signedIn.status() === 401) {
      const registered = await outside.post("/api/auth/register", { data });
      expect(registered.ok(), `registering ${username}: ${await registered.text()}`).toBeTruthy();
      signedIn = await outside.post("/api/auth/signin", { data });
    }
    expect(signedIn.ok(), `signing ${username} in: ${await signedIn.text()}`).toBeTruthy();
    const session = sessionWith((await signedIn.json()).token);

    // A first visit is offered an introduction, which would cover the page.
    const seen = await outside.put("/api/me/preferences/tours", {
      headers: session.headers,
      data: SEEN,
    });
    expect(seen.ok(), await seen.text()).toBeTruthy();

    mkdirSync(dirname(kept), { recursive: true });
    writeFileSync(kept, JSON.stringify({ ...remembered(), [username]: session.token }));
    return session;
  } finally {
    await outside.dispose();
  }
}

/** Makes this browser theirs, whoever's it was. */
export async function becomes(context: BrowserContext, baseURL: string, { token }: Session) {
  await context.clearCookies({ name: "baraza_session" });
  await context.addCookies([
    { name: "baraza_session", value: token, url: baseURL, httpOnly: true, sameSite: "Lax" },
  ]);
}

/** A page of theirs, in a browser of its own, which whoever asked closes. */
export async function pageOf(
  browser: Browser,
  baseURL: string,
  username: Person,
  options: BrowserContextOptions = {},
) {
  const session = await sessionOf(baseURL, username);
  const context = await browser.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
    ...options,
  });
  await becomes(context, baseURL, session);
  return context.newPage();
}

/**
 * A session of the founder's that nothing else uses, for a check that ends it.
 *
 * Refusing the request to sign out is not enough to protect the one the others
 * share: where a service worker is running, not every engine lets a check
 * stand in for the server.
 */
export async function founderAgain(baseURL: string): Promise<Session> {
  const outside = await playwrightRequest.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
  });
  try {
    const signedIn = await outside.post("/api/auth/signin", {
      data: { username: "founder", password: PASSWORD },
    });
    expect(signedIn.ok(), `signing the founder in: ${await signedIn.text()}`).toBeTruthy();
    return sessionWith((await signedIn.json()).token);
  } finally {
    await outside.dispose();
  }
}
