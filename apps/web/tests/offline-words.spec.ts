import { createServer, request as ask, type Server } from "node:http";
import type { AddressInfo } from "node:net";

import { expect, test, type Page } from "@playwright/test";

/*
 * The words of the interface, opened without a connection.
 *
 * They are files of their own, so an application whose code is all kept can
 * still open with "nav.settings" where a word should be. What the browser keeps
 * of them by itself hides that: files that were just built count as fresh for a
 * while. So each check reaches the baraza through an address of its own, which
 * says how long they may be kept, can bring out a new version, and can be taken
 * away. The last rather than telling the browser that it is offline: Firefox,
 * told so by a check, opens no page at all.
 */

const WORDS = "/_locales/index/";
/** What the list of a worker says of the page, or of the words. */
const PAGE_ENTRY = /\{[^{}]*"\/"[^{}]*\}/g;
const WORDS_ENTRY = /\{[^{}]*"_locales\/[^{}]*\},?/g;

// Several loads, and a worker or two to install.
test.describe.configure({ timeout: 120_000 });

let door: Server;
let home: string;
let away: boolean;
/** For how long the browser may keep the words by itself. */
let good: string;
/** What is served: this build, one that kept no words, or the one after. */
let version: "this" | "before" | "next";
/** Which words were asked for from outside the browser. */
let asked: string[];

/** The same file, as the version being served has it. */
function inVersion(path: string, body: string): string {
  if (version === "before" && path === "/sw.js") return body.replace(WORDS_ENTRY, "");
  if (version !== "next") return body;
  if (path === "/") return body.replace("<html", '<html data-version="next"');
  if (path === `${WORDS}en/data.json`) return body.replaceAll('"Settings"', '"Settings, next"');
  if (path !== "/sw.js") return body;
  const anew = (entry: string) => entry.replace(/(revision"?:")/, "$1next");
  return body.replace(PAGE_ENTRY, anew).replace(WORDS_ENTRY, anew);
}

test.beforeEach(async ({ baseURL }) => {
  away = false;
  good = "no-store";
  version = "this";
  asked = [];

  const inside = new URL(baseURL!);
  door = createServer((incoming, outgoing) => {
    if (away) return incoming.socket.destroy();
    const path = incoming.url!.split("?")[0]!;
    if (path.startsWith("/_locales/")) asked.push(path);
    // Whole and as it is, so that it can be changed on its way.
    const headers = Object.fromEntries(
      Object.entries(incoming.headers).filter(
        ([name, value]) => value !== undefined && !/^(if-|accept-encoding)/.test(name),
      ),
    );
    const onward = ask(
      {
        host: inside.hostname,
        port: inside.port,
        method: incoming.method,
        path: incoming.url,
        headers,
      },
      (answer) => {
        const parts: Buffer[] = [];
        answer.on("data", (part: Buffer) => parts.push(part));
        answer.on("end", () => {
          let body = Buffer.concat(parts);
          if (path === "/" || path === "/sw.js" || path.startsWith(WORDS)) {
            body = Buffer.from(inVersion(path, body.toString()));
            answer.headers["content-length"] = String(body.length);
          }
          if (path.startsWith(WORDS)) answer.headers["cache-control"] = good;
          outgoing.writeHead(answer.statusCode!, answer.headers);
          outgoing.end(body);
        });
      },
    );
    onward.on("error", () => outgoing.destroy());
    incoming.pipe(onward);
  });
  // Nothing here waits for the live connection.
  door.on("upgrade", (_, socket) => socket.destroy());
  await new Promise<void>((ready) => door.listen(0, "127.0.0.1", ready));
  home = `http://127.0.0.1:${(door.address() as AddressInfo).port}`;
});
test.afterEach(() => {
  door.closeAllConnections();
  door.close();
});

function leave() {
  away = true;
  door.closeAllConnections();
}

/** One visit, by the end of which everything that is kept has been. */
async function visit(page: Page) {
  await page.goto(home);
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
  await expect(settings(page, "Settings")).toBeVisible();
}

/** Opened again, by the worker now that there is one. */
async function open(page: Page) {
  await page.goto(home);
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
}

/** Brings out another version, and waits until the browser has all of it. */
async function release(page: Page, which: typeof version) {
  version = which;
  await page.evaluate(async () => {
    await (await navigator.serviceWorker.getRegistration())!.update();
  });
  await expect
    .poll(
      () =>
        page.evaluate(async () =>
          Boolean((await navigator.serviceWorker.getRegistration())!.waiting),
        ),
      { timeout: 30_000 },
    )
    .toBe(true);
}

/** The waiting version takes over, as somebody asks it to. */
async function takeOver(page: Page) {
  await page.evaluate(() => ((window as { old?: boolean }).old = true));
  await page.getByRole("button", { name: "Reload", exact: true }).click({ timeout: 15_000 });
  await page.waitForFunction(() => !(window as { old?: boolean }).old);
}

const settings = (page: Page, word: string) =>
  page.getByRole("link", { name: word, exact: true }).first();
const speak = (page: Page, language: string) =>
  page.context().addCookies([{ name: "user-locale", value: language, url: home }]);

for (const [what, header] of [
  ["emptied its cache", "no-store"],
  // Kept, with a date to ask again by, and no longer good without asking.
  ["kept them for as long as it may", "max-age=0"],
] as const) {
  test(`has its words offline when the browser has ${what}`, async ({ page }) => {
    good = header;
    await visit(page);
    // The words of the application's one page, and not a copy of them.
    expect(asked.filter((path) => !path.startsWith(WORDS))).toEqual([]);
    leave();

    await open(page);
    await expect(settings(page, "Settings")).toBeVisible();

    // A language that was never on the screen here.
    await speak(page, "sw");
    await open(page);
    await expect(settings(page, "Mipangilio")).toBeVisible();
    await expect(page.locator("body")).not.toContainText("nav.");
  });
}

test("brings the words to an application installed before they were kept", async ({ page }) => {
  version = "before";
  await visit(page);
  await open(page);
  await release(page, "this");
  await takeOver(page);
  leave();

  await open(page);
  await expect(settings(page, "Settings")).toBeVisible();
  await speak(page, "sw");
  await open(page);
  await expect(settings(page, "Mipangilio")).toBeVisible();
});

for (const how of ["when it is told to", "when every window was closed"] as const) {
  test(`changes the words together with the application, ${how}`, async ({ page, context }) => {
    await visit(page);
    await open(page);
    await release(page, "next");

    // The new version has arrived, and the old one is still what runs.
    const root = page.locator("html");
    await page.reload();
    await expect(settings(page, "Settings")).toBeVisible();
    await expect(root).not.toHaveAttribute("data-version");

    if (how === "when it is told to") {
      await takeOver(page);
      leave();
      await open(page);
    } else {
      leave();
      await page.close();
      page = await context.newPage();
      // A browser takes its time over the change once nobody is looking.
      await page.waitForTimeout(3_000);
      await open(page);
    }
    await expect(settings(page, "Settings, next")).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("data-version", "next");
  });
}
