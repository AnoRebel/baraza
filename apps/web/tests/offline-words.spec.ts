import { createHash } from "node:crypto";
import { createServer, request as ask, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { gunzipSync, gzipSync } from "node:zlib";

import { expect as expected, test, type Page } from "@playwright/test";

import { SEEN } from "./introductions";
import { speak } from "./language.helpers";
import { asFounder } from "./stored-session";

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

// Several loads, and a worker or two to install, which keep a busy machine busy.
const expect = expected.configure({ timeout: 20_000 });
test.describe.configure({ timeout: 120_000 });

let door: Server;
let home: string;
let away: boolean;
/** For how long the browser may keep the words by itself. */
let good: string;
/** What is served: this build, one that kept no words, or the one after. */
let version: "this" | "before" | "next";
/** What is answered in place of the words, by a server only half upgraded. */
let instead: string | undefined;
/** The English words, as this build has them. */
let english: string;
/** Which words were asked for from outside the browser. */
let asked: string[];

const reworded = (words: string) => words.replaceAll('"Settings"', '"Settings, next"');

/** The same file, as the version being served has it. */
function inVersion(path: string, body: string): string {
  if (instead !== undefined && path.startsWith(WORDS)) return instead;
  if (version === "before" && path === "/sw.js") return body.replace(WORDS_ENTRY, "");
  if (version !== "next") return body;
  if (path === "/") return body.replace("<html", '<html data-version="next"');
  if (path === `${WORDS}en/data.json`) return reworded(body);
  if (path !== "/sw.js") return body;
  const anew = (entry: string) => entry.replace(/(revision"?:")/, "$1next");
  const digest = createHash("sha384").update(reworded(english)).digest("base64");
  return body
    .replace(PAGE_ENTRY, anew)
    .replace(WORDS_ENTRY, anew)
    .replace(/\{[^{}]*index\/en\/data\.json[^{}]*\}/, (entry) =>
      entry.replace(/(integrity"?:")[^"]*/, `$1sha384-${digest}`),
    );
}

test.beforeEach(async ({ baseURL }) => {
  away = false;
  good = "no-store";
  version = "this";
  asked = [];
  instead = undefined;

  const inside = new URL(baseURL!);
  english = await (await fetch(new URL(`${WORDS}en/data.json`, inside))).text();
  door = createServer((incoming, outgoing) => {
    if (away) return incoming.socket.destroy();
    const path = incoming.url!.split("?")[0]!;
    if (path.startsWith("/_locales/")) asked.push(path);
    // Always the whole of it, so that it can be changed on its way.
    const headers = Object.fromEntries(
      Object.entries(incoming.headers).filter(
        ([name, value]) => value !== undefined && !name.startsWith("if-"),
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
            const packed = answer.headers["content-encoding"] === "gzip";
            body = Buffer.from(inVersion(path, (packed ? gunzipSync(body) : body).toString()));
            if (packed) body = gzipSync(body);
            delete answer.headers["transfer-encoding"];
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
test.afterEach(async ({ baseURL }) => {
  door.closeAllConnections();
  door.close();
  // Opened offline, a page cannot tell which introductions were given, and
  // gives them again. The checks after these are not to find one.
  await fetch(new URL("/api/me/preferences/tours", baseURL), {
    method: "PUT",
    headers: { ...asFounder(), "Content-Type": "application/json" },
    body: JSON.stringify(SEEN),
  });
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

/** Brings out another version, and says how the browser's installing it ends. */
async function release(page: Page, which: typeof version) {
  version = which;
  return page.evaluate(async () => {
    const registration = (await navigator.serviceWorker.getRegistration())!;
    await registration.update();
    const next = registration.installing ?? registration.waiting;
    return new Promise((done) => {
      const look = () => {
        if (!next || ["installed", "redundant"].includes(next.state)) done(next?.state);
      };
      next?.addEventListener("statechange", look);
      look();
    });
  });
}

/** The waiting version takes over, as somebody asks it to. */
async function takeOver(page: Page) {
  await page.evaluate(() => ((window as { old?: boolean }).old = true));
  await page.getByRole("button", { name: "Reload", exact: true }).click({ timeout: 15_000 });
  await page.waitForFunction(() => !(window as { old?: boolean }).old);
  // Open again, or what follows would cut its loading short.
  await page.locator("nav").first().waitFor();
}

const settings = (page: Page, word: string) =>
  page.getByRole("link", { name: word, exact: true }).first();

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

    // A language that was never on the screen here, at once and the next time.
    // The introduction comes first, as it does offline.
    await page.locator(".driver-popover").waitFor();
    await page.keyboard.press("Escape");
    await settings(page, "Settings").click();
    await page.getByRole("tab", { name: "Appearance" }).click();
    await page.getByRole("button", { name: "Kiswahili", exact: true }).click();
    await expect(settings(page, "Mipangilio")).toBeVisible();
    await open(page);
    await expect(settings(page, "Mipangilio")).toBeVisible();
    await expect(page.locator("body")).not.toContainText("nav.");
  });
}

test("brings the words to an application installed before they were kept", async ({ page }) => {
  version = "before";
  await visit(page);
  await open(page);
  expect(await release(page, "this")).toBe("installed");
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
    expect(await release(page, "next")).toBe("installed");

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
      // A browser takes its time over the change once nobody is looking, and
      // does not make it while the old version is open.
      await expect(async () => {
        await page.goto("about:blank");
        await open(page);
        await expect(page.locator("html")).toHaveAttribute("data-version", "next", {
          timeout: 500,
        });
      }).toPass({ timeout: 30_000 });
    }
    await expect(settings(page, "Settings, next")).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("data-version", "next");
  });
}

test("does not take a new version whose words are not its own", async ({ page }) => {
  await visit(page);
  await open(page);

  // The words of the version before, and the application's page for a file that
  // is not there yet. Both are answers like any other.
  for (const wrong of [english, "<!DOCTYPE html><html></html>"]) {
    instead = wrong;
    asked = [];
    expect(await release(page, "next")).toBe("redundant");
    expect(asked).not.toEqual([]);

    leave();
    await open(page);
    await expect(settings(page, "Settings")).toBeVisible();
    await expect(page.locator("html")).not.toHaveAttribute("data-version");
    // Closed before the connection is back, with the introduction it gave.
    await page.goto("about:blank");
    away = false;
    await open(page);
  }

  instead = undefined;
  expect(await release(page, "next")).toBe("installed");
  await takeOver(page);
  leave();
  await open(page);
  await expect(settings(page, "Settings, next")).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("data-version", "next");
});
