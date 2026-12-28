import {
  type BrowserContext,
  expect,
  type Page,
  request,
  test,
  type Worker,
} from "@playwright/test";

import { keepReply, keptReplies } from "./notifications.helpers";
import { sessionOf } from "./people";

/*
 * Answering a message from its notification.
 *
 * What the page does with a reply that was not sent is checked in every engine.
 * The worker's own part is checked in Chromium, the one engine a check can reach
 * a worker in, by handing it what a browser would. Nothing is ever shown on a
 * desktop: what would be is written down instead.
 */

const run = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 5);
const box = (page: Page) => page.getByRole("textbox", { name: /message/i });

async function openGeneral(page: Page) {
  await page.goto("/");
  await page
    .getByRole("link", { name: /General/i })
    .first()
    .click();
  await box(page).waitFor();
  const me = (await (await page.request.get("/api/me")).json()) as { id: string };
  return { room: new URL(page.url()).pathname.split("/").pop()!, person: me.id };
}

/** Something the neighbour says in the channel, or in a thread there. */
async function said(baseURL: string, room: string, body: string, root?: string) {
  const { headers } = await sessionOf(baseURL, "neighbour");
  const theirs = await request.newContext({
    baseURL,
    extraHTTPHeaders: headers,
    storageState: { cookies: [], origins: [] },
  });
  try {
    await theirs.post(`/api/rooms/${room}/join`);
    const to = root ? `threads/${encodeURIComponent(root)}/replies` : "messages";
    const sent = await theirs.post(`/api/rooms/${room}/${to}`, { data: { body } });
    expect(sent.ok(), await sent.text()).toBeTruthy();
    return ((await sent.json()) as { id: string }).id;
  } finally {
    await theirs.dispose();
  }
}

test("a reply that was not sent is in the message box, after what was there", async ({
  page,
  baseURL,
}) => {
  // It waits for the service worker, which not every engine installs quickly.
  test.slow();
  const { room, person } = await openGeneral(page);
  await box(page).fill("about the hall");
  await keepReply(page, { person, room, text: "on my way" });
  await keepReply(page, { person: "somebody-else", room, text: "not hers" });

  // The conversation is open already, and its window is come back to.
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(box(page)).toHaveValue("about the hall\non my way");
  await expect.poll(() => keptReplies(page)).toEqual(["not hers"]);
  await page.reload();
  await expect(box(page)).toHaveValue("about the hall\non my way");
  await box(page).fill("");

  // One in a thread is for the thread's box, though its message has gone.
  const root = await said(baseURL!, room, `a thread ${run()}`);
  await said(baseURL!, room, "in it", root);
  await keepReply(page, { person, room, thread: root, text: "in the thread" });
  await page.reload();
  await box(page).waitFor();
  await page.goto(`/rooms/${room}?thread=${encodeURIComponent(root)}&write=1`);
  const reply = page.getByRole("textbox", { name: /reply/i });
  await expect(reply).toHaveValue("in the thread");
  await expect(reply).toBeFocused();
  await expect(page.locator("textarea").first()).toHaveValue("");
  await expect.poll(() => keptReplies(page)).toEqual(["not hers"]);
});

test("notifications speak the language of whoever is here", async ({ page, context }) => {
  // It waits for the service worker, which not every engine installs quickly.
  test.slow();
  await openGeneral(page);
  const url = new URL("/", page.url()).href;
  await context.addCookies([{ name: "user-locale", value: "sw", url }]);
  await page.reload();
  const words = () =>
    page.evaluate(async () => {
      const said = await (await caches.open("baraza-notifications")).match("/notifications/words");
      return said?.json();
    });
  await expect
    .poll(words, { timeout: 30_000 })
    .toMatchObject({ reply: "Jibu", markRead: "Weka alama kuwa imesomwa", decline: "Kataa" });
});

/** What the worker would have shown, and closed. */
interface Shown {
  title: string;
  body?: string;
  tag: string;
  actions?: { action: string; type?: string; title: string }[];
  data: Record<string, unknown>;
}

/** The worker, once it runs the page, with the desktop taken away from it. */
async function workerOf(context: BrowserContext, page: Page): Promise<Worker> {
  await page.evaluate(() => navigator.serviceWorker.ready);
  const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
  await worker.evaluate(() => {
    const here = self as unknown as { shown: unknown[]; registration: ServiceWorkerRegistration };
    here.shown = [];
    here.registration.showNotification = async (title, options) => {
      here.shown.push({ title, ...options });
    };
  });
  return worker;
}
const shown = (worker: Worker) =>
  worker.evaluate(() => (self as unknown as { shown: unknown[] }).shown) as Promise<Shown[]>;

/** Hands the worker an event as a browser would, and waits until it is done with it. */
const hand = (worker: Worker, type: "push" | "notificationclick", given: object) =>
  worker.evaluate(
    async ({ type, given }) => {
      const event = new Event(type);
      const work: Promise<unknown>[] = [];
      const { notification, payload, ...rest } = given as Record<string, unknown>;
      const had = {
        ...rest,
        ...(notification ? { notification: { ...notification, close() {} } } : {}),
        ...(payload ? { data: { json: () => payload } } : {}),
        waitUntil: (promise: Promise<unknown>) => work.push(promise),
      };
      for (const [name, value] of Object.entries(had)) {
        Object.defineProperty(event, name, { value });
      }
      self.dispatchEvent(event);
      await Promise.all(work);
    },
    { type, given },
  );

test("a message is answered from its notification", async ({ page, context, browserName }) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  const baseURL = test.info().project.use.baseURL ?? "http://127.0.0.1:8099";
  const { room, person } = await openGeneral(page);
  const worker = await workerOf(context, page);
  const event = await said(baseURL, room, `are you coming? ${run()}`);

  await hand(worker, "push", {
    payload: {
      title: "Neighbour in General",
      body: "are you coming?",
      room,
      event,
      person,
      reply: true,
    },
  });
  const [notice] = await shown(worker);
  expect(notice).toMatchObject({
    tag: `message:${event}`,
    data: { room, event, person },
    actions: [
      { action: "reply", type: "text", title: "Reply" },
      { action: "read", title: "Mark as read" },
    ],
  });

  // Typed in the notification, and there for everybody.
  const answer = `on my way ${run()}`;
  await hand(worker, "notificationclick", {
    action: "reply",
    reply: answer,
    notification: { data: notice!.data },
  });
  await expect(page.getByText(answer, { exact: true })).toBeVisible();
  expect(await keptReplies(page)).toEqual([]);
  expect(await shown(worker)).toHaveLength(1);

  // Refused: said so, and in the message box of the page that is open.
  await box(page).fill("half written");
  await hand(worker, "notificationclick", {
    action: "reply",
    reply: "to a message that has gone",
    notification: { data: { ...notice!.data, event: "$gone" } },
  });
  await expect(box(page)).toHaveValue("half written\nto a message that has gone");
  expect((await shown(worker))[1]).toMatchObject({
    title: "Your reply wasn't sent",
    body: "Open the conversation to try again",
    data: { room, person, unsent: true },
  });

  /*
   * With nothing typed, as where the browser has no box for it: the page that
   * is open goes there itself, without being loaded anew.
   */
  await page.getByRole("link", { name: "Help", exact: true }).first().click();
  await page.waitForURL(/\/help/);
  await page.evaluate(() => ((window as unknown as { same: boolean }).same = true));
  await hand(worker, "notificationclick", {
    action: "reply",
    reply: null,
    notification: { data: { room, person } },
  });
  await page.waitForURL(new RegExp(`/rooms/${room}`));
  await expect(box(page)).toBeFocused();
  expect(await page.evaluate(() => (window as unknown as { same?: boolean }).same)).toBe(true);
  await box(page).fill("");
});
