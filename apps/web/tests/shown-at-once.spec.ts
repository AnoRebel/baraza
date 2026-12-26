import {
  type APIRequestContext,
  type BrowserContext,
  expect,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { SEEN } from "./introductions";
import { png } from "./media.helpers";
import { asFounder } from "./stored-session";

/*
 * What happens in a conversation that is open shows there, and in what the
 * device keeps of it, without the page being opened again.
 */

const password = "correct horse battery staple";
const run = Date.now().toString(36);

let outside: APIRequestContext;
let founder: Record<string, string>;
let neighbour: Record<string, string>;
let token: string;

async function send(
  method: "post" | "put" | "delete",
  path: string,
  data?: unknown,
  headers = founder,
) {
  const response = await outside[method](path, { headers, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  const text = await response.text();
  return text ? JSON.parse(text) : undefined;
}

let channels = 0;
async function newChannel(): Promise<string> {
  const slug = `at-once-${run}-${(channels += 1)}`;
  const { id } = await send("post", "/api/rooms", { slug, name: slug, topic: "What shows" });
  await send("post", `/api/rooms/${id}/join`, {}, neighbour);
  return id;
}

const say = async (room: string, body: string, headers = founder, attachmentIds: string[] = []) =>
  (await send("post", `/api/rooms/${room}/messages`, { body, attachmentIds }, headers))
    .id as string;
const reply = (room: string, root: string, body: string, headers = founder) =>
  send("post", `/api/rooms/${room}/threads/${encodeURIComponent(root)}/replies`, { body }, headers);

async function photo(room: string, name: string, headers = founder) {
  const response = await outside.post(`/api/rooms/${room}/attachments`, {
    headers,
    multipart: { file: { name, mimeType: "image/png", buffer: png([90, 140, 60]) } },
  });
  expect(response.ok(), await response.text()).toBeTruthy();
  const { id } = await response.json();
  return { id: id as string, message: await say(room, `sent ${name}`, headers, [id]) };
}

async function visit(page: Page, room: string) {
  await page.goto(`/rooms/${room}`);
  await page.locator("[data-message-id]").first().waitFor();
}

/** The other person's own browser. */
async function asNeighbour(context: BrowserContext, baseURL: string) {
  await context.addCookies([{ name: "baraza_session", value: token, url: baseURL }]);
  return context.newPage();
}

const thread = (page: Page) => page.getByRole("complementary", { name: "Thread" });
/** The request that reads one thread. */
const reads = (root: string) => (url: URL) =>
  decodeURIComponent(url.pathname).endsWith(`/threads/${root}`);
const row = (page: Page, id: string) => page.locator(`[id="message-${id}"]`);

test.beforeAll(async ({ baseURL }) => {
  outside = await playwrightRequest.newContext({ baseURL: baseURL! });
  founder = asFounder();
  const data = { username: "neighbour", password };
  let signedIn = await outside.post("/api/auth/signin", { data });
  if (!signedIn.ok()) {
    await outside.post("/api/auth/register", { data });
    signedIn = await outside.post("/api/auth/signin", { data });
  }
  token = (await signedIn.json()).token;
  neighbour = { Authorization: `Bearer ${token}` };
  await send("put", "/api/me/preferences/tours", SEEN, neighbour);
});
test.afterAll(() => outside?.dispose());

test("blocking somebody takes away what they said, there and then", async ({
  browser,
  baseURL,
}) => {
  const room = await newChannel();
  const mine = await say(room, "from me", neighbour);
  await reply(room, mine, "a reply of theirs");
  await reply(room, mine, "a reply of mine", neighbour);
  const theirs = await say(room, "something unkind");
  const context = await browser.newContext({ storageState: undefined });
  try {
    const page = await asNeighbour(context, baseURL!);
    await visit(page, room);
    await row(page, mine)
      .getByRole("button", { name: /2 replies/ })
      .click();
    await expect(thread(page).getByText("a reply of theirs")).toBeVisible();

    await row(page, theirs).getByText("something unkind").click({ button: "right" });
    await page.getByRole("menuitem", { name: /^Block / }).click();
    const question = page.getByRole("alertdialog").or(page.getByRole("dialog"));
    await expect(question).toContainText("no longer see their messages");
    await question.getByRole("button", { name: /^Block/ }).click();

    await expect(page.getByText("something unkind")).toHaveCount(0);
    await expect(thread(page).getByText("a reply of theirs")).toHaveCount(0);
    await expect(thread(page).getByText("a reply of mine")).toBeVisible();
    await expect(page.getByText("Could not block")).toHaveCount(0);
  } finally {
    const { id } = await (await outside.get("/api/me", { headers: founder })).json();
    await outside.delete(`/api/me/blocks/${id}`, { headers: neighbour });
    await context.close();
  }
});

test("blocking somebody while reading back takes what they said out of what is kept", async ({
  browser,
  baseURL,
}) => {
  const room = await newChannel();
  // Above it, so that there is a place to stay at once it has gone.
  await say(room, "good morning", neighbour);
  const theirs = await say(room, "something unkind");
  for (let n = 1; n <= 40; n += 1) await say(room, `line ${n}\nand another`, neighbour);
  const context = await browser.newContext({ storageState: undefined });
  try {
    const page = await asNeighbour(context, baseURL!);
    await visit(page, room);
    const kept = () => page.evaluate(() => localStorage.getItem("baraza.lastseen"));
    await expect.poll(kept).toContain("something unkind");

    await page
      .locator("[data-message-id]")
      .first()
      .locator("xpath=ancestor::*[contains(@class,'overflow-y-auto')]")
      .evaluate((element) => (element.scrollTop = 0));
    await row(page, theirs).getByText("something unkind").click({ button: "right" });
    await page.getByRole("menuitem", { name: /^Block / }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: /^Block/ })
      .click();

    await expect(page.getByText("something unkind")).toHaveCount(0);
    await expect.poll(kept).not.toContain("something unkind");
    expect(await kept()).toContain("line 1");
  } finally {
    const { id } = await (await outside.get("/api/me", { headers: founder })).json();
    await outside.delete(`/api/me/blocks/${id}`, { headers: neighbour });
    await context.close();
  }
});

test("a thread that answers late is not shown under another", async ({ page }) => {
  const room = await newChannel();
  const first = await say(room, "the first thread");
  await reply(room, first, "said in the first");
  const second = await say(room, "the second thread");
  await reply(room, second, "said in the second");

  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route(reads(first), async (route) => {
    const response = await route.fetch();
    await held;
    await route.fulfill({ response });
  });
  await visit(page, room);
  await row(page, first)
    .getByRole("button", { name: /1 reply/ })
    .click();
  await row(page, second)
    .getByRole("button", { name: /1 reply/ })
    .click();
  await expect(thread(page).getByText("said in the second")).toBeVisible();

  const late = page.waitForResponse((response) => reads(first)(new URL(response.url())));
  letGo();
  await late;
  await page.waitForTimeout(500);
  await expect(thread(page).getByText("said in the first")).toHaveCount(0);
  await expect(thread(page).getByText("said in the second")).toBeVisible();
});

test("a reply that comes while its thread is opening stays", async ({ page }) => {
  const room = await newChannel();
  const root = await say(room, "the subject");
  await reply(room, root, "already there");

  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  let asked = () => {};
  const read = new Promise<void>((resolve) => (asked = resolve));
  await page.route(reads(root), async (route) => {
    const response = await route.fetch();
    asked();
    await held;
    await route.fulfill({ response });
  });
  await visit(page, room);
  await row(page, root)
    .getByRole("button", { name: /1 reply/ })
    .click();
  await read;
  await reply(room, root, "came meanwhile", neighbour);
  await page.waitForTimeout(1000);
  letGo();

  await expect(thread(page).getByText("already there")).toBeVisible();
  await expect(thread(page).getByText("came meanwhile")).toBeVisible();
});

test("a deleted message is not kept to read offline", async ({ page }) => {
  const room = await newChannel();
  await say(room, "staying");
  const words = `regretted ${run}`;
  const gone = await say(room, words, neighbour);
  await visit(page, room);
  const kept = () => page.evaluate(() => localStorage.getItem("baraza.lastseen"));
  await expect.poll(kept).toContain(words);

  await send(
    "delete",
    `/api/rooms/${room}/messages/${encodeURIComponent(gone)}`,
    undefined,
    neighbour,
  );
  await expect(row(page, gone)).not.toContainText(words);
  expect(await kept()).not.toContain(words);
  expect(await kept()).toContain("staying");
});

test("a photo marked sensitive is covered wherever it is open", async ({ page }) => {
  const room = await newChannel();
  const { id, message } = await photo(room, "field.png", neighbour);
  await reply(room, message, "nice", neighbour);
  await visit(page, room);
  await row(page, message)
    .getByRole("button", { name: /1 reply/ })
    .click();
  await expect(page.locator(`img[alt="field.png"]`)).toHaveCount(2);

  const loading = page.locator('[aria-busy="true"], .animate-pulse');
  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: true }, neighbour);
  await expect(page.locator(`img[alt="field.png"]`)).toHaveCount(0);
  await expect(page.getByText("Marked sensitive")).toHaveCount(2);
  await expect(loading).toHaveCount(0);
  const kept = await page.evaluate(() => localStorage.getItem("baraza.lastseen"));
  expect(kept).toContain('"sensitive":true');

  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: false }, neighbour);
  await expect(page.locator(`img[alt="field.png"]`)).toHaveCount(2);
});

test("a photo open in the viewer closes when it is marked", async ({ page }) => {
  const room = await newChannel();
  const { id, message } = await photo(room, "river.png", neighbour);
  await visit(page, room);
  await row(page, message).locator(`img[alt="river.png"]`).click();
  await expect(page.getByRole("dialog", { name: "river.png" })).toBeVisible();

  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: true }, neighbour);
  await expect(page.getByRole("dialog", { name: "river.png" })).toHaveCount(0);

  // And beside the conversation, among its files.
  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: false }, neighbour);
  await page
    .locator("header")
    .getByRole("button", { name: "Media and files", exact: true })
    .click();
  const files = page.getByRole("complementary", { name: "Media and files" });
  await expect(
    files.getByRole("listitem").getByRole("button", { name: "river.png" }).first(),
  ).toBeVisible();
  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: true }, neighbour);
  await expect(files.getByRole("button", { name: /Marked sensitive/ })).toBeVisible();
});

test("marking one's own photo keeps the place, and says when it failed", async ({ page }) => {
  const room = await newChannel();
  const { message } = await photo(room, "hill.png");
  for (let n = 1; n <= 40; n += 1) await say(room, `line ${n}\nand another`);
  await visit(page, room);
  const list = page
    .locator("[data-message-id]")
    .first()
    .locator("xpath=ancestor::*[contains(@class,'overflow-y-auto')]");
  await list.evaluate((element) => (element.scrollTop = 0));
  const picture = row(page, message).locator(`img[alt="hill.png"]`);
  await expect(picture).toBeVisible();
  const before = await list.evaluate((element) => element.scrollTop);

  const mark = async () => {
    await row(page, message).getByText("sent hill.png").click({ button: "right" });
    await page.getByRole("menuitem", { name: "Mark as sensitive" }).click();
  };
  await page.route("**/api/attachments/*/sensitive", (route) => route.abort());
  await mark();
  await expect(page.getByText("Not everything could be marked as sensitive")).toBeVisible();
  await page.unroute("**/api/attachments/*/sensitive");

  const asked: string[] = [];
  page.on("request", (request) => {
    if (/\/messages(\?|$)/.test(request.url())) asked.push(request.url());
  });
  await mark();
  await expect(row(page, message).getByText("Marked sensitive")).toBeVisible();
  expect(asked).toEqual([]);
  expect(Math.abs((await list.evaluate((element) => element.scrollTop)) - before)).toBeLessThan(80);
});

test("the count beside a conversation goes when it is opened", async ({ page }) => {
  const room = await newChannel();
  await visit(page, await newChannel().then(async (id) => (await say(id, "elsewhere"), id)));
  await say(room, "news", neighbour);
  // Opened by its address, so that the counts are asked for as it opens.
  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route("**/api/rooms/*/read", async (route) => {
    await held;
    await route.continue();
  });
  await page.goto(`/rooms/${room}`);
  const link = page.locator(`nav a[href$="/rooms/${room}"]`);
  await expect(link).toContainText("1");
  letGo();
  await expect(link).not.toContainText(/\b1\b(?!-)/);
  await expect(page).not.toHaveTitle(/^\(1\)/);
});

test("Escape closes a picture opened from a thread, and not the thread", async ({ page }) => {
  const room = await newChannel();
  const { message } = await photo(room, "bridge.png");
  await reply(room, message, "where is this?", neighbour);
  await visit(page, room);
  await row(page, message)
    .getByRole("button", { name: /1 reply/ })
    .click();
  await thread(page).locator(`img[alt="bridge.png"]`).click();
  await expect(page.getByRole("dialog", { name: "bridge.png" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog", { name: "bridge.png" })).toHaveCount(0);
  // What goes takes a moment to leave.
  await page.waitForTimeout(500);
  await expect(thread(page)).toBeVisible();
  // The box has the keyboard once a thread is open: out of it first.
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await page.keyboard.press("Escape");
  await expect(thread(page)).toHaveCount(0);
});

test("a deleted message with nothing to do to it opens no menu", async ({ browser, baseURL }) => {
  const room = await newChannel();
  const gone = await say(room, "soon gone", neighbour);
  await say(room, "staying");
  await send(
    "delete",
    `/api/rooms/${room}/messages/${encodeURIComponent(gone)}`,
    undefined,
    neighbour,
  );
  const context = await browser.newContext({ storageState: undefined });
  const page = await asNeighbour(context, baseURL!);
  await visit(page, room);
  await row(page, gone).click({ button: "right" });
  await page.waitForTimeout(300);
  await expect(page.getByRole("menu")).toHaveCount(0);
  await context.close();
});

test("somebody who has left is not offered to edit or delete", async ({ browser, baseURL }) => {
  const room = await newChannel();
  const mine = await say(room, "said before leaving", neighbour);
  await send("post", `/api/rooms/${room}/leave`, {}, neighbour);
  const context = await browser.newContext({ storageState: undefined });
  const page = await asNeighbour(context, baseURL!);
  await visit(page, room);
  await expect(row(page, mine).getByRole("button", { name: "Delete message" })).toHaveCount(0);
  await row(page, mine).getByText("said before leaving").click({ button: "right" });
  await expect(page.getByRole("menuitem", { name: "Copy text" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: "Edit" })).toHaveCount(0);
  await expect(page.getByRole("menuitem", { name: "Delete message" })).toHaveCount(0);
  await context.close();
});

test("search and a new message are ready to type in as they open", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /^Search/ }).waitFor();
  await page.keyboard.press("ControlOrMeta+k");
  await expect(page.getByPlaceholder("Search channels, people and messages")).toBeFocused();
  await page.keyboard.type("new mess");
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("dialog", { name: /new message/i }).getByRole("combobox"),
  ).toBeFocused();
});
