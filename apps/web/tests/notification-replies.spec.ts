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

test("a reply about an event is on the event's page, which has no message box", async ({
  page,
}) => {
  // It waits for the service worker, which not every engine installs quickly.
  test.slow();
  const { person } = await openGeneral(page);
  const starts = Date.now() + 86_400_000;
  const made = await page.request.post("/api/events", {
    data: {
      title: `Party ${run()}`,
      kind: "meetup",
      visibility: "public",
      timeZone: "Africa/Dar_es_Salaam",
      startsAt: new Date(starts).toISOString(),
      endsAt: new Date(starts + 3_600_000).toISOString(),
    },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
  const { id: room } = (await made.json()) as { id: string };
  await keepReply(page, { person, room, text: "I bring the chairs" });
  await keepReply(page, { person, room, thread: "$root", text: "in the thread" });

  // Where pressing the notification leads.
  await page.goto(`/rooms/${room}?at=%24said&write=1`);
  await page.waitForURL(new RegExp(`/events/${room}\\?at=`));
  const waiting = page.locator("[data-unsent-replies]");
  await expect(waiting).toContainText("I bring the chairs");
  await expect(waiting).not.toContainText("in the thread");
  await expect(waiting.getByRole("button", { name: "Copy" })).toBeVisible();
  await waiting.getByRole("button", { name: "Delete" }).click();
  await expect(waiting).toBeHidden();
  await expect.poll(() => keptReplies(page)).toEqual(["in the thread"]);

  await page.goto(`/rooms/${room}?at=%24said&thread=%24root`);
  await expect(waiting).toContainText("in the thread");
});

/** What the worker would have shown, and whether it closed it. */
interface Shown {
  title: string;
  body?: string;
  tag: string;
  actions?: { action: string; type?: string; title: string }[];
  data: Record<string, unknown>;
  closed: boolean;
}

const at = (path: string) => new RegExp(`${path}(\\?|$)`);

/** The worker, once it runs the page, with the desktop taken away from it. */
async function workerOf(context: BrowserContext, page: Page): Promise<Worker> {
  await page.evaluate(() => navigator.serviceWorker.ready);
  const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
  await worker.evaluate(() => {
    interface Notice extends NotificationOptions {
      title: string;
      closed: boolean;
    }
    const here = self as unknown as { shown: Notice[]; registration: ServiceWorkerRegistration };
    here.shown = [];
    here.registration.showNotification = async (title, options) => {
      here.shown.push({ title, closed: false, ...options });
    };
    here.registration.getNotifications = async () =>
      here.shown
        .filter(({ closed }) => !closed)
        .map((notice) => ({ ...notice, close: () => (notice.closed = true) })) as never;
    // A window comes to the front only for a press on something real. Its page
    // is told what it would notice by itself.
    const { WindowClient } = self as unknown as { WindowClient: { prototype: WindowClient } };
    WindowClient.prototype.focus = async function (this: WindowClient) {
      this.postMessage({ type: "REPLYING" });
      return this;
    };
  });
  return worker;
}
const shown = (worker: Worker) =>
  worker.evaluate(() => (self as unknown as { shown: unknown[] }).shown) as Promise<Shown[]>;

/** The tags of those that are still showing. */
const showing = async (worker: Worker) =>
  (await shown(worker)).filter(({ closed }) => !closed).map(({ tag }) => tag);

/** Shows a notification, as if from before. */
const showed = (worker: Worker, tag: string, data: object) =>
  worker.evaluate(
    ([tag, data]) =>
      (self as unknown as ServiceWorkerGlobalScope).registration.showNotification("Before", {
        tag,
        data,
      }),
    [tag, data] as const,
  );

/**
 * Hands the worker an event as a browser would, and waits until it is done with
 * it. A notification is one of those shown, by its tag, or one from nowhere.
 */
const hand = (worker: Worker, type: "push" | "notificationclick", given: object) =>
  worker.evaluate(
    async ({ type, given }) => {
      const event = new Event(type);
      const work: Promise<unknown>[] = [];
      const { notification, payload, ...rest } = given as Record<string, unknown> & {
        notification?: { tag?: string };
      };
      const { registration } = self as unknown as ServiceWorkerGlobalScope;
      const one = (await registration.getNotifications()).find(
        ({ tag }) => tag === notification?.tag,
      );
      const had = {
        ...rest,
        ...(notification ? { notification: one ?? { ...notification, close() {} } } : {}),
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
  // Away from the conversation, which a second after it is opened closes the
  // notifications about it, and would close this one before it is answered.
  await page.goto("/help");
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

  // Typed in the notification, and there for everybody. With it go the earlier
  // ones of that conversation, and no other.
  await showed(worker, "earlier", { room, person, event: "$earlier", at: 1 });
  await showed(worker, "later", { room, person, event: "$later", at: Date.now() + 60_000 });
  await showed(worker, "thread", { room, person, event: "$in", thread: "$root", at: 1 });
  const answer = `on my way ${run()}`;
  await hand(worker, "notificationclick", {
    action: "reply",
    reply: answer,
    notification: { tag: notice!.tag },
  });
  expect(await showing(worker)).toEqual(["later", "thread"]);
  await page.goto(`/rooms/${room}`);
  await expect(page.getByText(answer, { exact: true })).toBeVisible();
  expect(await keptReplies(page)).toEqual([]);
  // And the rest of them once the conversation is open.
  await expect.poll(() => showing(worker)).toEqual(["thread"]);

  // Refused: said so, and in the message box of the page that is open.
  await box(page).fill("half written");
  await hand(worker, "notificationclick", {
    action: "reply",
    reply: "to a message that has gone",
    notification: { data: { ...notice!.data, event: "$gone" } },
  });
  await expect(box(page)).toHaveValue("half written\nto a message that has gone");
  expect((await shown(worker)).at(-1)).toMatchObject({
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

test("a notification that holds the only copy of a reply stays until its writer signs out", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  const { room, person } = await openGeneral(page);
  const worker = await workerOf(context, page);
  await showed(worker, "copy", { room, person, unsent: true, words: "on my way" });
  await showed(worker, "unsent", { room, person, unsent: true });
  await showed(worker, "message", { room, person, event: "$e", at: 1 });
  await showed(worker, "theirs", { room: "r", person: "somebody-else", event: "$e", at: 1 });

  await hand(worker, "notificationclick", { action: "", notification: { tag: "copy" } });
  await expect.poll(() => showing(worker)).toEqual(["copy", "theirs"]);

  await page.evaluate(
    (detail) => window.dispatchEvent(new CustomEvent("baraza:signed-out", { detail })),
    person,
  );
  await expect.poll(() => showing(worker)).toEqual(["theirs"]);
});

test("pressing a notification goes to its conversation, and leaves the others", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  test.slow();
  const { room, person } = await openGeneral(page);
  const name = `another-${run()}`;
  const made = await page.request.post("/api/rooms", {
    data: { slug: name, name, visibility: "public" },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
  const { id: another } = (await made.json()) as { id: string };
  const worker = await workerOf(context, page);

  // The page shows one conversation, and the notification is about another.
  await page.goto("/help");
  await showed(worker, "here", { room, person, event: "$here", at: 1 });
  await page.goto(`/rooms/${another}`);
  await box(page).waitFor();
  await showed(worker, "another", { room: another, person, event: "$another", at: 1 });
  await expect.poll(() => showing(worker)).toEqual(["here", "another"]);
  await hand(worker, "notificationclick", { action: "", notification: { tag: "here" } });
  await page.waitForURL(at(`/rooms/${room}`));
  await page.waitForTimeout(1500);
  expect(await showing(worker)).toEqual(["another"]);
});

test("pressing a notification goes to the window that shows its conversation", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  const { room } = await openGeneral(page);
  const worker = await workerOf(context, page);
  const second = await context.newPage();
  await second.goto("/help");
  await second.bringToFront();
  await hand(worker, "notificationclick", { action: "reply", notification: { data: { room } } });
  await expect(page).toHaveURL(/write=1/);
  await expect(second).toHaveURL(at("/help"));
});

test("pressing a notification while the page is loading is heeded", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  const { room } = await openGeneral(page);
  const worker = await workerOf(context, page);
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  let asked = () => {};
  const waits = new Promise<void>((resolve) => (asked = resolve));
  await page.route("**/api/me", async (route) => {
    asked();
    await held;
    await route.continue();
  });
  await page.goto("/help", { waitUntil: "commit" });
  await waits;
  await hand(worker, "notificationclick", { action: "", notification: { data: { room } } });
  answer();
  await page.waitForURL(at(`/rooms/${room}`));
  await box(page).waitFor();
});

test("a page that does not answer a pressed notification is loaded anew", async ({
  page,
  context,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "no other engine lets a check reach a worker");
  const { room } = await openGeneral(page);
  const worker = await workerOf(context, page);
  await page.addInitScript(() =>
    navigator.serviceWorker.addEventListener("message", (event) =>
      event.stopImmediatePropagation(),
    ),
  );
  await page.goto("/help");
  await page.getByRole("heading").first().waitFor();
  await page.evaluate(() => ((window as unknown as { same: boolean }).same = true));
  await hand(worker, "notificationclick", { action: "", notification: { data: { room } } });
  await page.waitForURL(at(`/rooms/${room}`));
  expect(await page.evaluate(() => (window as unknown as { same?: boolean }).same)).toBeUndefined();
});
