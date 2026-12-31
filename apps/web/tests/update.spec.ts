import { createServer, request as ask, type Server } from "node:http";
import { connect, type AddressInfo } from "node:net";

import { expect, test, type Page } from "@playwright/test";

import { violations } from "./axe.helpers";
import { asFounder } from "./stored-session";

/*
 * A new version arriving while the old one is open.
 *
 * What makes a browser say there is one is a service worker that is not the
 * one it has, byte for byte. So each check reaches the baraza through an
 * address of its own that passes everything on, and from the moment a version
 * is released there, adds a line to the worker. The browser does the rest as it
 * would: installs it, keeps it waiting, and hands over when it is told to. The
 * application behind it is the same build before and after.
 */

const LINES = { better: [], fixed: null };
const about = (version: string, en: string, sw: string) => ({
  version,
  date: "2027-01-15",
  en: { new: [en], ...LINES },
  sw: { new: [sw], ...LINES },
});
const WORDS = [
  about("9.1.0", "Find <b>every</b> photo in one place.", "Pata picha zote mahali pamoja."),
  about("9.0.1", "Calls connect sooner.", "Simu zinaunganishwa haraka."),
];

// Two loads, a worker to install, and the waits this is about.
test.describe.configure({ timeout: 60_000 });

let door: Server;
let home: string;
let channel: string;
/** The answer at /whats-new.json: words, another text, or none ever. */
let news: { body?: string; type?: string };
let released: boolean;
/** What the next version's worker does besides, as a line of its own. */
let besides: string;

test.beforeEach(async ({ baseURL }, { workerIndex }) => {
  released = false;
  besides = "";
  // Kept by the browser for an hour, where it is allowed to.
  news = { body: "[]" };

  const inside = new URL(baseURL!);
  door = createServer((incoming, outgoing) => {
    if (incoming.url === "/whats-new.json") {
      if (news.body === undefined) return;
      const type = news.type ?? "application/json";
      outgoing.writeHead(200, { "Content-Type": type, "Cache-Control": "max-age=3600" });
      outgoing.end(news.body);
      return;
    }
    const { method, url } = incoming;
    // The worker whole and as it is, rather than packed, or not at all because
    // the browser has the one before.
    const { host, cookie } = incoming.headers;
    // WebKit asks for it with no cookie, and one that is undefined is refused.
    const headers = url === "/sw.js" ? { host, ...(cookie && { cookie }) } : incoming.headers;
    const onward = ask(
      { host: inside.hostname, port: inside.port, method, path: url, headers },
      (answer) => {
        const extra = url === "/sw.js" && released ? `\n// The next version.\n${besides}\n` : "";
        if (extra) delete answer.headers["content-length"];
        outgoing.writeHead(answer.statusCode!, answer.headers);
        answer.pipe(outgoing, { end: false });
        answer.on("end", () => outgoing.end(extra));
      },
    );
    onward.on("error", () => outgoing.destroy());
    incoming.pipe(onward);
  });
  door.on("upgrade", ({ method, url, rawHeaders }, socket) => {
    const onward = connect(Number(inside.port), inside.hostname, () => {
      const lines = rawHeaders.map((each, at) => (at % 2 ? `${each}\r\n` : `${each}: `)).join("");
      onward.write(`${method} ${url} HTTP/1.1\r\n${lines}\r\n`);
      socket.pipe(onward).pipe(socket);
    });
    onward.on("error", () => socket.destroy());
    socket.on("error", () => onward.destroy());
  });
  await new Promise<void>((ready) => door.listen(0, "127.0.0.1", ready));
  home = `http://127.0.0.1:${(door.address() as AddressInfo).port}`;

  const slug = `update-${workerIndex}-${Date.now().toString(36)}`;
  const made = await fetch(new URL("/api/rooms", inside), {
    method: "POST",
    headers: { ...asFounder(), "Content-Type": "application/json" },
    body: JSON.stringify({ slug, name: slug }),
  });
  channel = `${home}/rooms/${((await made.json()) as { id: string }).id}`;
});
test.afterEach(() => {
  door.closeAllConnections();
  door.close();
});

/** Open, and run by the service worker, as every visit but the first is. */
async function visit(page: Page, address: string) {
  await page.goto(address);
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
  await page.reload();
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
  await page.locator("nav").first().waitFor();
}

/** Puts a new version on the baraza, and has the page look, as it does hourly. */
async function release(page: Page) {
  released = true;
  await page.evaluate(async () => {
    const registration = await navigator.serviceWorker.getRegistration();
    await registration!.update();
  });
  await expect
    .poll(() =>
      page.evaluate(async () =>
        Boolean((await navigator.serviceWorker.getRegistration())!.waiting),
      ),
    )
    .toBe(true);
}

const box = (page: Page) => page.getByRole("dialog", { name: "Baraza 9.1 is ready" });
const strip = (page: Page) => page.getByText("A new version is ready.");

test("says what is new in every version since, once", async ({ page }) => {
  await visit(page, `${home}/help`);
  // The old version's, which the browser now keeps.
  await page.evaluate(() => fetch("/whats-new.json").then((answer) => answer.text()));
  news.body = JSON.stringify(WORDS);
  await release(page);

  await expect(box(page)).toBeFocused();
  await expect(box(page).getByRole("heading")).toHaveText([
    "Baraza 9.1 is ready",
    "Baraza 9.1",
    "New",
    "Baraza 9.0.1",
    "New",
  ]);
  await expect(box(page)).toContainText("Find <b>every</b> photo in one place.");
  expect(await violations(page, "[data-update-news]")).toEqual([]);
  expect(await page.evaluate(() => caches.match("/whats-new.json").then(Boolean))).toBe(false);

  // Tab goes round inside it.
  for (const name of ["More details", "Later", "Reload now", "More details"]) {
    await page.keyboard.press("Tab");
    await expect(box(page).getByText(name, { exact: true })).toBeFocused();
  }

  await page.keyboard.press("Escape");
  await expect(box(page)).toHaveCount(0);
  await page.getByRole("link", { name: "Settings" }).first().click();
  await page.waitForURL("**/settings");
  // Longer than the words may take.
  await page.waitForTimeout(6_000);
  await expect(box(page)).toHaveCount(0);
  await expect(strip(page)).toHaveCount(0);
});

for (const [what, answer] of [
  ["the application's own page", { body: "<!DOCTYPE html><html></html>", type: "text/html" }],
  ["words only for versions it has", { body: JSON.stringify([about("0.1.0", "Old.", "Zamani.")]) }],
  ["nothing at all", {}],
] as const) {
  test(`says only that there is one when the answer is ${what}`, async ({ page }) => {
    await visit(page, `${home}/help`);
    news = answer;
    await release(page);

    await expect(strip(page)).toBeVisible({ timeout: 8_000 });
    await expect(page.locator("[data-update-news]")).toHaveCount(0);
    await page.getByRole("button", { name: "Not now" }).click();
    await expect(strip(page)).toHaveCount(0);
  });
}

test("waits for somebody writing, and keeps what they wrote", async ({ page }) => {
  await visit(page, channel);
  const composer = page.getByRole("textbox", { name: /^Message/ });
  await composer.fill("Nusu ya ujumbe");
  news.body = JSON.stringify(WORDS);
  await release(page);

  // Past the five seconds after a key.
  await page.waitForTimeout(7_000);
  await expect(box(page)).toHaveCount(0);
  await expect(strip(page)).toHaveCount(0);
  await expect(composer).toBeFocused();

  await composer.blur();
  await expect(box(page)).toBeVisible();

  await page.evaluate(() => ((window as { old?: boolean }).old = true));
  await box(page).getByRole("button", { name: "Reload now" }).click();
  await page.waitForFunction(() => !(window as { old?: boolean }).old);
  await expect(composer).toHaveValue("Nusu ya ujumbe");
  expect(
    await page.evaluate(async () =>
      Boolean((await navigator.serviceWorker.getRegistration())!.waiting),
    ),
  ).toBe(false);
  await expect(box(page)).toHaveCount(0);
});

test("reloads somebody on their first visit too", async ({ page }) => {
  // No service worker runs the page yet, so the next one does not wait either.
  await page.goto(`${home}/help`);
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
  await expect
    .poll(() =>
      page.evaluate(async () => (await navigator.serviceWorker.getRegistration())!.active!.state),
    )
    .toBe("activated");
  expect(await page.evaluate(() => navigator.serviceWorker.controller)).toBeNull();
  news.body = JSON.stringify(WORDS);
  released = true;
  await page.evaluate(async () => {
    await (await navigator.serviceWorker.getRegistration())!.update();
  });

  await page.evaluate(() => ((window as { old?: boolean }).old = true));
  await box(page).getByRole("button", { name: "Reload now" }).click();
  await page.waitForFunction(() => !(window as { old?: boolean }).old);
});

test("says nothing without words on a first visit, where it may be the first worker", async ({
  page,
}) => {
  await page.goto(`${home}/help`);
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
  expect(await page.evaluate(() => navigator.serviceWorker.controller)).toBeNull();
  const asked = page.waitForResponse("**/whats-new.json");
  released = true;
  await page.evaluate(async () => {
    await (await navigator.serviceWorker.getRegistration())!.update();
  });
  await asked;
  await page.waitForTimeout(1_000);
  await expect(strip(page)).toHaveCount(0);
});

test("reloads into the new version when no worker runs the page and another tab is open", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only here can a page be loaded past its worker");
  await visit(page, `${home}/help`);
  const other = await context.newPage();
  await other.goto(`${home}/help`);
  await other.waitForFunction(() => navigator.serviceWorker.controller !== null);
  // Loaded past the worker, as holding Shift does.
  const browser = await context.newCDPSession(page);
  await browser.send("Page.reload", { ignoreCache: true });
  await page.waitForFunction(() => navigator.serviceWorker?.controller === null);
  await page.locator("nav").first().waitFor();

  // Slow to take over, and says which one it is.
  besides = `
    const take = self.skipWaiting.bind(self);
    self.skipWaiting = () => new Promise((done) => setTimeout(done, 1000)).then(take);
    self.addEventListener("message", ({ ports }) => ports[0]?.postMessage("next"));`;
  news.body = JSON.stringify(WORDS);
  await release(page);
  let loads = 0;
  page.on("load", () => (loads += 1));
  await box(page).getByRole("button", { name: "Reload now" }).click();
  // Into the old version first, it would load again as soon as the next one
  // takes over.
  await expect.poll(() => loads).toBeGreaterThan(0);
  await page.waitForTimeout(3_000);
  expect(loads).toBe(1);
  // The worker that answered for this page, which stays with it.
  const which = await page.evaluate(
    () =>
      new Promise((done) => {
        const { port1, port2 } = new MessageChannel();
        port1.onmessage = ({ data }) => done(data);
        setTimeout(done, 2_000, "the one before");
        navigator.serviceWorker.controller!.postMessage({ type: "which" }, [port2]);
      }),
  );
  expect(which).toBe("next");
});

test("can be put off again when the new version never takes over", async ({ page }) => {
  await visit(page, `${home}/help`);
  besides = "self.skipWaiting = async () => {};";
  news.body = JSON.stringify(WORDS);
  await release(page);
  await box(page).getByRole("button", { name: "Reload now" }).click();

  // Not while it may yet reload, and the keyboard stays in the window.
  const later = box(page).getByRole("button", { name: "Later" });
  await expect(later).toBeDisabled();
  await expect(box(page)).toBeFocused();
  await page.keyboard.press("Escape");
  await page.waitForTimeout(1_000);
  await expect(box(page)).toBeVisible();

  await expect(later).toBeEnabled({ timeout: 12_000 });
  await later.click();
  await expect(box(page)).toHaveCount(0);
  await expect(strip(page)).toHaveCount(0);
});

test("makes way for another dialog and for somebody calling", async ({ page, baseURL }) => {
  await fetch(new URL("/api/admin/features/calls", baseURL), {
    method: "PUT",
    headers: { ...asFounder(), "Content-Type": "application/json" },
    body: JSON.stringify({ enabled: true }),
  });
  // Said on every connection the page has: calls and direct transfers have one
  // each, and either may be opened last.
  const live: { send: (frame: string) => void }[] = [];
  await page.routeWebSocket(/\/api\/live/, (socket) => {
    live.push(socket);
    socket.connectToServer();
  });
  const say = (type: string, payload: object) => {
    for (const socket of live) socket.send(JSON.stringify({ type, payload }));
  };
  // A microphone that is asked for until the check says otherwise.
  await page.addInitScript(() => {
    // On the prototype: WebKit may forget what is set on the object itself.
    MediaDevices.prototype.getUserMedia = () =>
      new Promise((_, refuse) => {
        (window as { refuse?: () => void }).refuse = () => refuse(new Error("refused"));
      });
  });
  await visit(page, `${home}/help`);
  await page.keyboard.press("?");
  const shortcuts = page.getByRole("dialog", { name: "Keyboard shortcuts" });
  await shortcuts.waitFor();

  news.body = JSON.stringify(WORDS);
  await release(page);
  await page.waitForTimeout(1_500);
  await expect(box(page)).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(box(page)).toBeVisible();

  say("call.ring", {
    call: "00000000-0000-4000-8000-000000000001",
    roomId: "00000000-0000-4000-8000-000000000002",
    roomName: "",
    kind: "direct",
    from: { userId: "u", username: "amina", displayName: "Amina", address: "amina@one.example" },
  });
  const ringing = page.getByRole("alertdialog");
  await expect(ringing).toBeVisible();
  await expect(box(page)).toHaveCount(0);
  // Really there to be pressed, with nothing over it.
  await ringing.getByRole("button", { name: "Decline", exact: true }).click({ trial: true });

  // Answered: the ring goes at once, and there is no call to see until the
  // microphone has been given.
  await ringing.getByRole("button", { name: "Answer", exact: true }).click();
  await expect(ringing).toHaveCount(0);
  await page.waitForTimeout(3_000);
  await expect(box(page)).toHaveCount(0);

  await page.evaluate(() => (window as { refuse?: () => void }).refuse!());
  await expect(box(page)).toBeVisible();
});
