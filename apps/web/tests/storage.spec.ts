import {
  type APIRequestContext,
  expect,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { violations } from "./axe.helpers";
import { png } from "./media.helpers";
import { pageOf, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * Administration, Storage: what the baraza's files take, by conversation and by
 * person, and removing some without being shown what may not be seen.
 *
 * The files here are larger than any the other checks share, so that they come
 * first, and are looked for by the conversation they are in.
 */

const run = Date.now().toString(36);
const megabyte = 1024 * 1024;
const person = "keeper";

let founder: APIRequestContext;
let keeper: APIRequestContext;

async function send(
  who: APIRequestContext,
  method: "get" | "post" | "put" | "delete",
  path: string,
  data?: unknown,
) {
  const response = await who[method](path, { data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  const text = await response.text();
  return text ? JSON.parse(text) : undefined;
}

let made = 0;
/** A document of a given size, unlike any other. */
function document(size: number): Buffer {
  const start = `%PDF-1.4\n% storage ${run} ${(made += 1)}\n`;
  return Buffer.concat([Buffer.from(start), Buffer.alloc(size - start.length, 32)]);
}

const uploaded: string[] = [];
async function upload(who: APIRequestContext, roomId: string, name: string, buffer: Buffer) {
  const response = await who.post(`/api/rooms/${roomId}/attachments`, {
    multipart: { file: { name, mimeType: "application/octet-stream", buffer } },
  });
  expect(response.ok(), `${name} was refused: ${await response.text()}`).toBeTruthy();
  const { id } = (await response.json()) as { id: string };
  uploaded.push(id);
  return id;
}

async function share(who: APIRequestContext, roomId: string, name: string, buffer: Buffer) {
  const id = await upload(who, roomId, name, buffer);
  await send(who, "post", `/api/rooms/${roomId}/messages`, {
    body: `here is ${run}`,
    attachmentIds: [id],
  });
  return id;
}

async function channel(who: APIRequestContext, name: string, visibility = "private") {
  const slug = `${name}-${run}`;
  const { id } = await send(who, "post", "/api/rooms", { slug, name: slug, topic: "", visibility });
  return { id: id as string, name: slug };
}

test.beforeAll(async ({ baseURL }) => {
  const calling = (extraHTTPHeaders: { Authorization: string }) =>
    playwrightRequest.newContext({ baseURL: baseURL!, extraHTTPHeaders, storageState: undefined });
  founder = await calling(asFounder());
  keeper = await calling((await sessionOf(baseURL!, person)).headers);
});

test.afterAll(async () => {
  for (const id of uploaded) {
    await founder.delete(`/api/attachments/${id}`);
    await keeper.delete(`/api/attachments/${id}`);
  }
  await founder.dispose();
  await keeper.dispose();
});

const main = (page: Page) => page.getByRole("main");
const files = (page: Page) => page.getByRole("list", { name: "Files" });
const question = (page: Page) => page.getByRole("dialog");
const remove = (page: Page) => page.getByRole("button", { name: "Delete", exact: true });
const why = (page: Page) => question(page).getByRole("textbox", { name: "Reason" });

/** The page of the person whose files they are, signed in as them. */
const asKeeper = (page: Page, baseURL: string) =>
  pageOf(page.context().browser()!, baseURL, person);

test("a file nobody named is removed from a channel the admin is not in", async ({
  page,
  baseURL,
}) => {
  const plans = await channel(keeper, "plans");
  const id = await share(keeper, plans.id, `secret-${run}.pdf`, document(24 * megabyte));
  await share(keeper, plans.id, `other-secret-${run}.pdf`, document(2 * megabyte));
  const theirs = await asKeeper(page, baseURL!);
  await theirs.goto(`/rooms/${plans.id}`);
  await expect(theirs.getByText(`secret-${run}.pdf`).first()).toBeVisible();

  // From where an admin finds how much is used, and where the other pages are.
  await page.goto("/settings?tab=more");
  await expect(page.getByRole("link", { name: "Storage", exact: true })).toBeVisible();
  await page.goto("/admin");
  await page.getByRole("link", { name: /^Attachments/ }).click();
  await expect(page).toHaveURL(/\/storage$/);
  await expect(main(page)).toContainText(
    "A file sent twice is stored once, so these can add up to more than the total.",
  );
  await expect(main(page)).toContainText("Previews, profile pictures and backups are not counted.");
  await expect(main(page).getByRole("link", { name: "Backups" })).toBeVisible();

  const row = main(page).getByRole("link", { name: `#${plans.name}` });
  await expect(row).toContainText("26.0 MB");
  await expect(row).toContainText("2 files");
  await row.click();
  await expect(page.getByRole("heading", { name: `#${plans.name}` })).toBeVisible();

  const large = files(page).getByRole("listitem").filter({ hasText: "24.0 MB" });
  await expect(large).toContainText("Name hidden");
  await expect(large).toContainText("Document");
  await expect(large).toContainText(person);
  await expect(main(page)).not.toContainText("secret");
  await large.getByRole("button", { name: /^Why the name is hidden/ }).click();
  await expect(question(page)).toHaveText(
    "You are not in this conversation, so its files are not shown to you.",
  );
  await page.keyboard.press("Escape");

  await large.getByRole("checkbox", { name: /^Select Name hidden, Document, 24.0 MB/ }).check();
  await remove(page).click();
  await expect(question(page)).toHaveAccessibleName("Delete this document?");
  await expect(question(page)).toContainText("This frees up to 24.0 MB.");
  await expect(question(page)).toContainText("The message stays.");
  await expect(question(page)).not.toContainText("Other barazas");
  // Nothing goes without a reason.
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(question(page).getByRole("alert")).toHaveText("Write a reason first.");
  await expect(why(page)).toBeFocused();
  await why(page).fill(`the disk is full ${run}`);
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(question(page)).toHaveCount(0);
  await expect(page.getByText("Document removed")).toBeVisible();
  await expect(large).toHaveCount(0);
  await expect(files(page).getByRole("listitem")).toHaveCount(1);

  // The people there are told at once, and never why or by whom to look.
  await expect(theirs.getByText("Document removed")).toBeVisible();
  await expect(theirs.getByText(`other-secret-${run}.pdf`).first()).toBeVisible();
  await theirs.context().close();

  await page.goBack();
  await expect(row).toContainText("2.0 MB");

  await page.goto("/audit");
  await expect(
    main(page)
      .getByRole("row", { name: /file\.removed/ })
      .filter({ hasText: `the disk is full ${run}` }),
  ).toBeVisible();
  const log = (await send(founder, "get", "/api/admin/audit?limit=100&action=file.removed")) as {
    targetId: string;
    detail: string;
  }[];
  const entry = log.find(({ targetId }) => targetId === id)!;
  expect(JSON.parse(entry.detail)).toMatchObject({
    reason: `the disk is full ${run}`,
    room: plans.id,
    size: 24 * megabyte,
  });
  expect(JSON.stringify(log)).not.toContain("secret");
});

test("one person's files are shown where the admin may see them", async ({ page }) => {
  const open = await channel(founder, "open", "public");
  await send(keeper, "post", `/api/rooms/${open.id}/join`);
  const picture = `open-${run}.png`;
  await share(
    keeper,
    open.id,
    picture,
    Buffer.concat([png([90, 40, 160]), Buffer.alloc(25 * megabyte, 1)]),
  );
  const closed = await channel(keeper, "closed");
  await share(keeper, closed.id, `secret-closed-${run}.pdf`, document(26 * megabyte));
  const again = await channel(keeper, "again");
  await share(keeper, again.id, `secret-again-${run}.pdf`, document(1 * megabyte));

  await page.goto("/storage");
  await page.getByRole("tab", { name: "Conversations" }).focus();
  await page.keyboard.press("ArrowRight");
  const people = page.getByRole("tab", { name: "People" });
  await expect(people).toBeFocused();
  await expect(people).toHaveAttribute("aria-selected", "true");
  await page.getByRole("tabpanel", { name: "People" }).getByRole("link", { name: person }).click();

  const rows = files(page).getByRole("listitem");
  await expect(rows.first()).toContainText("Name hidden");
  await expect(rows.first()).toContainText(`#${closed.name}`);
  const shown = rows.filter({ hasText: picture });
  await expect(shown.locator("img")).toBeVisible();
  await shown.getByRole("button", { name: picture }).first().click();
  await expect(question(page).getByRole("img", { name: picture })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(shown.getByRole("button", { name: /^Go to message/ })).toBeVisible();

  await main(page).getByRole("button", { name: "Photos", exact: true }).click();
  await expect(rows).toHaveCount(1);
  await main(page).getByRole("button", { name: "All", exact: true }).click();
  await main(page).getByRole("combobox", { name: "Order" }).click();
  await page.getByRole("option", { name: "Newest first" }).click();
  await expect(rows.first()).toContainText(`#${again.name}`);

  // Opened again by its address, it is the same list.
  await page.reload();
  await expect(page.getByRole("heading", { name: person })).toBeVisible();
  await expect(rows.first()).toContainText(`#${closed.name}`);
  await main(page).getByRole("link", { name: "All people" }).click();
  await expect(people).toHaveAttribute("aria-selected", "true");
});

test("what cannot be removed says so, and the others go", async ({ page }) => {
  const room = await channel(keeper, "mixed");
  const waiting = await upload(
    keeper,
    room.id,
    `secret-waiting-${run}.pdf`,
    document(4 * megabyte),
  );
  await share(keeper, room.id, `secret-loose-${run}.pdf`, document(3 * megabyte));
  await page.route(/\/api\/admin\/storage\/files\?/, async (route) => {
    const response = await route.fetch();
    const answer = await response.json();
    // As in a channel that others share.
    for (const file of answer.files) file.conversation.shared = true;
    await route.fulfill({ response, json: answer });
  });
  await page.goto(`/storage?by=conversation&of=${room.id}`);
  const rows = files(page).getByRole("listitem");
  await expect(rows).toHaveCount(2);
  for (const box of await rows.getByRole("checkbox").all()) await box.check();
  await expect(main(page).getByText("2 files selected")).toBeVisible();
  await remove(page).click();
  await expect(question(page)).toHaveAccessibleName("Delete 2 files?");
  await expect(question(page)).toContainText("This frees up to 7.0 MB.");
  await expect(question(page)).toContainText("Other barazas may keep their copy.");
  await send(keeper, "post", `/api/rooms/${room.id}/scheduled`, {
    body: "later",
    sendAt: new Date(Date.now() + 86_400_000).toISOString(),
    attachments: [waiting],
  });
  await why(page).fill("too large");
  await question(page).getByRole("button", { name: "Delete" }).click();

  const problem = main(page).getByRole("alert");
  await expect(problem).toContainText("Name hidden, Document, 4.0 MB");
  await expect(problem).toContainText("This file is on a message that is waiting to be sent.");
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("Cannot be removed here");
  await expect(rows.getByRole("checkbox")).toHaveCount(0);
});

test("a file not sent yet is hidden from an admin in its channel, for its own reason", async ({
  page,
}) => {
  const room = await channel(founder, "drafts", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  await upload(keeper, room.id, `secret-draft-${run}.pdf`, document(3 * megabyte));
  await upload(founder, room.id, `mine-${run}.pdf`, document(2 * megabyte));

  await page.goto(`/storage?by=conversation&of=${room.id}`);
  const rows = files(page).getByRole("listitem");
  await expect(rows).toHaveCount(2);
  await expect(rows.last()).toContainText(`mine-${run}.pdf`);
  await expect(rows.first()).toContainText("Name hidden");
  await rows
    .first()
    .getByRole("button", { name: /^Why the name is hidden/ })
    .click();
  await expect(question(page)).toHaveText(
    "This file has not been sent yet, so it is not shown to you.",
  );
});

test("a file on a message that disappears is removed once the admin has seen it", async ({
  page,
}) => {
  const room = await channel(founder, "brief", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  const shareBriefly = async (body: string) => {
    const file = await upload(keeper, room.id, `secret-${run}.pdf`, document(2 * megabyte));
    const { id } = await send(keeper, "post", `/api/rooms/${room.id}/messages`, {
      body,
      attachmentIds: [file],
    });
    await send(keeper, "put", `/api/rooms/${room.id}/messages/${id}/lifetime`, {
      kind: "after_seeing",
      seconds: 3600,
    });
  };
  // Two alike, which nothing but their place tells apart.
  await shareBriefly("not for long");
  await shareBriefly("nor this");

  await page.goto(`/storage?by=conversation&of=${room.id}`);
  const rows = files(page).getByRole("listitem");
  await expect(rows).toHaveCount(2);
  for (const row of await rows.all()) {
    await expect(row).toContainText("Name hidden");
    await expect(row).toContainText("Cannot be removed here");
    await expect(row.getByRole("checkbox")).toHaveCount(0);
  }
  await rows
    .last()
    .getByRole("button", { name: /^Why the name is hidden/ })
    .click();
  await expect(question(page)).toHaveText(
    "This file is on a message that disappears once read, so it is not shown to you.",
  );
  await page.keyboard.press("Escape");

  await page.goto(`/rooms/${room.id}`);
  await nowSeen(room.id);
  // And one read as it arrives, without the conversation being loaded again.
  await shareBriefly("read as it arrives");
  await expect(page.getByText("read as it arrives", { exact: true })).toBeInViewport();
  await nowSeen(room.id);
  await page.goto(`/storage?by=conversation&of=${room.id}`);
  await expect(rows.getByRole("checkbox")).toHaveCount(3);
  await expect(rows.first()).toContainText("Name hidden");
  await expect(rows.first()).not.toContainText("Cannot be removed here");
  await rows.first().getByRole("checkbox").check();
  await remove(page).click();
  await why(page).fill("too large");
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(rows).toHaveCount(2);
});

/*
 * What counts as the admin having seen a message is that it was on their screen,
 * which the list tells: the file on it has an id from then on.
 */
async function sendBriefly(roomId: string, body: string, path = "messages") {
  const file = await upload(keeper, roomId, `brief-${run}.pdf`, document(1 * megabyte));
  const { id } = await send(keeper, "post", `/api/rooms/${roomId}/${path}`, {
    body,
    attachmentIds: [file],
  });
  await send(keeper, "put", `/api/rooms/${roomId}/messages/${id}/lifetime`, {
    kind: "after_seeing",
    seconds: 3600,
  });
  return id as string;
}
async function seen(roomId: string) {
  const list = await send(founder, "get", `/api/admin/storage/files?conversation=${roomId}`);
  // Beside any picture there, which is far smaller.
  const brief = list.files.filter(({ size }: { size: number }) => size > megabyte / 2);
  expect(brief).not.toHaveLength(0);
  return brief.every(({ id }: { id: string }) => id);
}
const nowSeen = (roomId: string) => expect.poll(() => seen(roomId), { timeout: 8000 }).toBe(true);
/** Longer than being on the screen takes to count, and to be told. */
const untilTold = 3000;
const marked = (page: Page, path: string) =>
  page.waitForResponse((answer) => answer.url().endsWith(`${path}/read`));

test("an older message is not seen until the reader scrolls up to it", async ({ page }) => {
  test.setTimeout(120_000);
  const room = await channel(founder, "far", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  await sendBriefly(room.id, "far back");
  for (let n = 0; n < 130; n += 1) {
    await send(keeper, "post", `/api/rooms/${room.id}/messages`, { body: `since then ${n}` });
  }

  const opened = marked(page, room.id);
  await page.goto(`/rooms/${room.id}`);
  expect((await opened).ok()).toBeTruthy();
  await expect(page.getByText("since then 129", { exact: true })).toBeInViewport();
  await expect(page.getByText("far back", { exact: true })).toHaveCount(0);
  expect(await seen(room.id)).toBe(false);

  await expect(async () => {
    await scrolling(page).evaluate((element) => (element.scrollTop = 0));
    await expect(page.getByText("far back", { exact: true })).toBeInViewport({ timeout: 500 });
  }).toPass();
  await nowSeen(room.id);
});

const scrolling = (page: Page) => page.locator("[aria-busy]").filter({ has: page.locator("time") });

/** A channel with a message that disappears, and others around it. */
async function amongOthers(name: string, before: number, after: number) {
  const room = await channel(founder, name, "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  const say = (body: string) => send(keeper, "post", `/api/rooms/${room.id}/messages`, { body });
  for (let n = 0; n < before; n += 1) await say(`before ${n}`);
  const brief = await sendBriefly(room.id, "in the middle");
  for (let n = 0; n < after; n += 1) await say(`after ${n}`);
  return { ...room, brief };
}

test("a message loaded above the screen is not seen until scrolled to", async ({ page }) => {
  test.setTimeout(120_000);
  const room = await amongOthers("above", 10, 40);
  const opened = marked(page, room.id);
  await page.goto(`/rooms/${room.id}`);
  await opened;
  await expect(page.getByText("after 39", { exact: true })).toBeInViewport();
  const message = page.getByText("in the middle", { exact: true });
  await expect(message).toHaveCount(1);
  await expect(message).not.toBeInViewport();
  await page.waitForTimeout(untilTold);
  expect(await seen(room.id)).toBe(false);

  await message.scrollIntoViewIfNeeded();
  await nowSeen(room.id);
});

test("on a phone in Swahili, the wide button back to the latest hides nothing", async ({
  page,
  baseURL,
}) => {
  test.setTimeout(120_000);
  // More after it than comes with it, or there is no way back to show.
  const room = await amongOthers("way-back", 20, 120);
  await page.context().addCookies([{ name: "user-locale", value: "sw", url: baseURL! }]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/rooms/${room.id}?at=${encodeURIComponent(room.brief)}`);
  const back = page.getByRole("button", { name: "Rudi kwenye ujumbe wa karibuni" });
  await expect(page.getByText("in the middle", { exact: true })).toBeInViewport();
  await expect(back).toBeInViewport();
  await nowSeen(room.id);
  await expect(back).toBeInViewport();
});

test("a message scrolled past quickly is not seen", async ({ page }) => {
  test.setTimeout(120_000);
  const room = await amongOthers("past", 40, 40);
  await page.goto(`/rooms/${room.id}`);
  await expect(page.getByText("after 39", { exact: true })).toBeInViewport();
  const message = page.getByText("in the middle", { exact: true });
  await expect(message).toHaveCount(1);

  // To the top in a third of a second, a frame at a time, and not past it before
  // it was drawn, however few frames there are.
  const passed = await scrolling(page).evaluate(async (list) => {
    const row = [...list.querySelectorAll("[data-message-id]")].find((one) =>
      one.textContent!.includes("in the middle"),
    )!;
    const from = list.scrollTop;
    const middle =
      from +
      row.getBoundingClientRect().top -
      list.getBoundingClientRect().top -
      (list.clientHeight - row.offsetHeight) / 2;
    const begun = performance.now();
    let drawn = false;
    for (let to = from; to > 0 && performance.now() - begun < 5000;) {
      await new Promise(requestAnimationFrame);
      to = from * Math.max(0, 1 - (performance.now() - begun) / 330);
      if (!drawn) to = Math.max(to, middle);
      list.scrollTop = to;
      const { top, bottom } = row.getBoundingClientRect();
      const view = list.getBoundingClientRect();
      drawn ||= top >= view.top && bottom <= view.bottom;
    }
    return drawn;
  });
  expect(passed, "it was never on the screen, so this would not notice").toBe(true);
  await expect(page.getByText("before 0", { exact: true })).toBeInViewport();
  await expect(message).not.toBeInViewport();
  await page.waitForTimeout(untilTold);
  expect(await seen(room.id)).toBe(false);

  await message.scrollIntoViewIfNeeded();
  await nowSeen(room.id);
});

test("what was on the screen is told as the page is left", async ({ page }) => {
  const room = await amongOthers("left", 0, 0);
  await page.goto(`/rooms/${room.id}`);
  await expect(page.getByText("in the middle", { exact: true })).toBeInViewport();
  // On the screen long enough, and not yet told with others.
  await page.waitForTimeout(1000);
  await page.goto("about:blank");
  await nowSeen(room.id);
});

test("going to a reply does not count the rest of its thread", async ({ page }) => {
  test.setTimeout(120_000);
  const room = await channel(founder, "found", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  const { id: root } = await send(keeper, "post", `/api/rooms/${room.id}/messages`, {
    body: "a question",
  });
  const replies = `threads/${encodeURIComponent(root)}/replies`;
  await sendBriefly(room.id, "the first answer", replies);
  let found = "";
  for (let n = 0; n < 40; n += 1) {
    ({ id: found } = await send(keeper, "post", `/api/rooms/${room.id}/${replies}`, {
      body: `answer ${n}`,
    }));
  }

  // As a search result, a pin or a notification leads there.
  await page.goto(`/rooms/${room.id}?at=${encodeURIComponent(found)}`);
  const thread = page.getByRole("complementary", { name: "Thread" });
  await expect(thread.getByText("answer 39", { exact: true })).toBeInViewport();
  const first = thread.getByText("the first answer", { exact: true });
  await expect(first).toHaveCount(1);
  await expect(first).not.toBeInViewport();
  await page.waitForTimeout(untilTold);
  expect(await seen(room.id)).toBe(false);

  await first.scrollIntoViewIfNeeded();
  await nowSeen(room.id);
});

/*
 * Messages are removed every five minutes, and this waits for that twice, so it
 * runs only when asked for: BARAZA_TEST_LIFETIMES=1.
 */
test("a message goes a while after everybody has really seen it, in a channel and a thread", async ({
  page,
  baseURL,
}) => {
  test.skip(!process.env.BARAZA_TEST_LIFETIMES, "takes up to eleven minutes");
  test.setTimeout(780_000);
  const nextPass = { timeout: 330_000, intervals: [2000] };
  const sender = await playwrightRequest.newContext({
    baseURL: baseURL!,
    extraHTTPHeaders: (await sessionOf(baseURL!, "sender")).headers,
  });

  const room = await channel(founder, "on-time", "public");
  for (const who of [keeper, sender]) await send(who, "post", `/api/rooms/${room.id}/join`);
  const say = async (body: string, path = "messages") =>
    (await send(sender, "post", `/api/rooms/${room.id}/${path}`, { body })).id as string;
  const inChannel = await say("brief in the channel");
  for (let n = 0; n < 40; n += 1) await say(`since then ${n}`);
  const root = await say("a question");
  const replies = `threads/${encodeURIComponent(root)}/replies`;
  const brief = [inChannel, await say("brief in the thread", replies)];
  const goesSoon = (id: string) =>
    send(sender, "put", `/api/rooms/${room.id}/messages/${id}/lifetime`, {
      kind: "after_seeing",
      seconds: 2,
    });
  for (const id of brief) await goesSoon(id);
  let last = "";
  for (let n = 0; n < 40; n += 1) last = await say(`answer ${n}`, replies);
  // Where the conversation opens, so that both see it at once.
  const atTheEnd = await say("brief at the end");
  await goesSoon(atTheEnd);
  // Asking for these is not seeing them.
  const gone = async () => {
    const channelled = await send(sender, "get", `/api/rooms/${room.id}/messages`);
    const threaded = await send(
      sender,
      "get",
      `/api/rooms/${room.id}/threads/${encodeURIComponent(root)}`,
    );
    const all: { id: string; redacted: boolean }[] = [...channelled.messages, ...threaded.replies];
    return all.filter(({ redacted }) => redacted).map(({ id }) => id);
  };

  const other = await asKeeper(page, baseURL!);
  const readers = [page, other];
  const inThread = (one: Page) => one.getByRole("complementary", { name: "Thread" });
  for (const one of readers) {
    await one.goto(`/rooms/${room.id}?at=${encodeURIComponent(last)}`);
    await expect(inThread(one).getByText("answer 39", { exact: true })).toBeInViewport();
    await expect(one.getByText("brief at the end", { exact: true })).toBeInViewport();
  }
  const look = async (one: Page) => {
    await one.getByText("brief in the channel", { exact: true }).scrollIntoViewIfNeeded();
    await inThread(one).getByText("brief in the thread", { exact: true }).scrollIntoViewIfNeeded();
  };
  await look(page);
  await expect.poll(gone, nextPass).toContain(atTheEnd);
  expect(await gone(), "gone before the other had seen them").toEqual([atTheEnd]);

  await look(other);
  await expect
    .poll(async () => (await gone()).sort(), nextPass)
    .toEqual([...brief, atTheEnd].sort());
  await other.context().close();
  await sender.dispose();
});

test("a message that arrives below the reader is not seen until they reach it", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const room = await channel(founder, "below", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  for (let n = 0; n < 40; n += 1) {
    await send(keeper, "post", `/api/rooms/${room.id}/messages`, { body: `before ${n}` });
  }
  const opened = marked(page, room.id);
  await page.goto(`/rooms/${room.id}`);
  await opened;
  await expect(page.getByText("before 39", { exact: true })).toBeInViewport();
  await scrolling(page).evaluate((element) => (element.scrollTop = 0));
  await expect(page.getByText("before 0", { exact: true })).toBeInViewport();

  await sendBriefly(room.id, "arrives below");
  const back = page.getByRole("button", { name: /back to latest/i });
  await expect(back).toContainText("1 new");
  await page.waitForTimeout(untilTold);
  expect(await seen(room.id)).toBe(false);

  await back.click();
  await nowSeen(room.id);
});

test("a message that arrives in a tab out of sight is seen on coming back", async ({ page }) => {
  const room = await channel(founder, "away", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  await send(keeper, "post", `/api/rooms/${room.id}/messages`, { body: "before" });
  const opened = marked(page, room.id);
  await page.goto(`/rooms/${room.id}`);
  await opened;
  const inSight = (yes: boolean) =>
    page.evaluate((hidden) => {
      Object.defineProperty(document, "hidden", { value: hidden, configurable: true });
      document.dispatchEvent(new Event("visibilitychange"));
    }, !yes);

  await inSight(false);
  await sendBriefly(room.id, "while away");
  await expect(page.getByText("while away", { exact: true })).toBeVisible();
  await page.waitForTimeout(untilTold);
  expect(await seen(room.id)).toBe(false);

  await inSight(true);
  await nowSeen(room.id);
});

test("a reply that arrives below the reader is not seen until they reach it", async ({ page }) => {
  test.setTimeout(120_000);
  const room = await channel(founder, "thread", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  const { id: root } = await send(keeper, "post", `/api/rooms/${room.id}/messages`, {
    body: "a question",
  });
  const thread = `threads/${encodeURIComponent(root)}`;
  let first = "";
  for (let n = 0; n < 40; n += 1) {
    const { id } = await send(keeper, "post", `/api/rooms/${room.id}/${thread}/replies`, {
      body: `answer ${n}`,
    });
    first ||= id;
  }
  const marks: string[] = [];
  page.on("request", (request) => {
    if (/\/threads\/.*\/read$/.test(request.url())) marks.push(request.url());
  });

  // Opened at its first reply, so with the rest still below.
  await page.goto(`/rooms/${room.id}?at=${encodeURIComponent(first)}`);
  const panel = page.getByRole("complementary", { name: "Thread" });
  await expect(panel.getByText("answer 0", { exact: true })).toBeInViewport();
  await sendBriefly(room.id, "an answer below", `${thread}/replies`);
  const reply = panel.getByText("an answer below", { exact: true });
  await expect(reply).toHaveCount(1);
  await page.waitForTimeout(untilTold);
  await expect(reply).not.toBeInViewport();
  expect(marks).toHaveLength(0);
  expect(await seen(room.id)).toBe(false);

  const threadMarked = () => page.waitForResponse(/\/threads\/.*\/read$/);
  const reached = threadMarked();
  await reply.scrollIntoViewIfNeeded();
  await reached;
  await nowSeen(room.id);

  // At the end by now, where what arrives is followed and read.
  const followed = threadMarked();
  await send(keeper, "post", `/api/rooms/${room.id}/${thread}/replies`, { body: "one more" });
  await followed;
  await expect(panel.getByText("one more", { exact: true })).toBeInViewport();
});

/** A conversation the admin has at its end, and something to open over it. */
async function covered(page: Page, name: string) {
  const room = await channel(founder, name, "public");
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  const picture = await upload(keeper, room.id, "poster.png", png([200, 60, 40]));
  const { id: root } = await send(keeper, "post", `/api/rooms/${room.id}/messages`, {
    body: "the poster",
    attachmentIds: [picture],
  });
  const { id: reply } = await send(
    keeper,
    "post",
    `/api/rooms/${room.id}/threads/${encodeURIComponent(root)}/replies`,
    { body: "an answer" },
  );
  await page.setViewportSize({ width: 390, height: 844 });
  const opened = marked(page, room.id);
  const open = (query = "") => page.goto(`/rooms/${room.id}${query}`);
  return { room, reply: reply as string, root: root as string, opened, open };
}

/** Sends something while the messages are covered, and checks it waits for them. */
async function arrivesUnseen(page: Page, roomId: string, path?: string) {
  const reported = page.waitForEvent("requestfinished", (request) => /\/read$/.test(request.url()));
  await sendBriefly(roomId, "behind it", path);
  await expect(page.getByText("behind it", { exact: true }).first()).toBeAttached();
  // The mark has moved, and says nothing of it.
  await reported;
  await page.waitForTimeout(untilTold);
  expect(await seen(roomId)).toBe(false);
}

test("on a phone, what arrives behind a thread is seen once it is closed", async ({ page }) => {
  const { room, reply, open } = await covered(page, "behind-thread");
  await open(`?at=${encodeURIComponent(reply)}`);
  const thread = page.getByRole("complementary", { name: "Thread" });
  await expect(thread.getByText("an answer", { exact: true })).toBeInViewport();
  await arrivesUnseen(page, room.id);
  await thread.getByRole("button", { name: "Close thread" }).click();
  await nowSeen(room.id);
});

test("on a phone, what arrives behind the files is seen once they are closed", async ({ page }) => {
  const { room, opened, open } = await covered(page, "behind-files");
  await open();
  await opened;
  await page.locator("[data-conversation-menu]").click();
  await page.getByRole("menuitem", { name: "Media and files" }).click();
  const panel = page.getByRole("complementary", { name: "Media and files" });
  await expect(panel).toBeInViewport();
  await arrivesUnseen(page, room.id);
  await panel.getByRole("button", { name: "Close media and files" }).click();
  await nowSeen(room.id);
});

test("what arrives behind a picture is seen once it is closed", async ({ page }) => {
  const { room, opened, open } = await covered(page, "behind-picture");
  await open();
  await opened;
  await page
    .getByRole("button", { name: /poster\.png/ })
    .first()
    .click();
  const viewer = page.getByRole("dialog", { name: "poster.png" });
  await expect(viewer).toBeVisible();
  await arrivesUnseen(page, room.id);
  await page.keyboard.press("Escape");
  await expect(viewer).toHaveCount(0);
  await nowSeen(room.id);
});

test("a reply that arrives behind a picture is seen once it is closed", async ({ page }) => {
  const { room, root, reply, open } = await covered(page, "thread-picture");
  const threadMarked = page.waitForResponse(/\/threads\/.*\/read$/);
  await open(`?at=${encodeURIComponent(reply)}`);
  await threadMarked;
  const thread = page.getByRole("complementary", { name: "Thread" });
  await thread
    .getByRole("button", { name: /poster\.png/ })
    .first()
    .click();
  const viewer = page.getByRole("dialog", { name: "poster.png" });
  await expect(viewer).toBeVisible();
  await arrivesUnseen(page, room.id, `threads/${encodeURIComponent(root)}/replies`);
  // Not Escape, which closes the thread as well.
  await viewer.getByRole("button", { name: "Close", exact: true }).click();
  await expect(viewer).toHaveCount(0);
  await nowSeen(room.id);
});

test("beside a thread, on a wide screen, the channel is still seen", async ({ page }) => {
  const { room, reply, open } = await covered(page, "beside-thread");
  await page.setViewportSize({ width: 1280, height: 800 });
  await open(`?at=${encodeURIComponent(reply)}`);
  await expect(page.getByRole("complementary", { name: "Thread" })).toBeVisible();
  await sendBriefly(room.id, "beside it");
  await expect(page.getByText("beside it", { exact: true })).toBeVisible();
  await nowSeen(room.id);
});

/** Runs a check with a feature on, and leaves it as it was. */
async function withFeature(feature: string, check: () => Promise<void>) {
  const features: { name: string; enabled: boolean }[] = await send(
    founder,
    "get",
    "/api/admin/features",
  );
  const wasOn = features.find(({ name }) => name === feature)!.enabled;
  await send(founder, "put", `/api/admin/features/${feature}`, { enabled: true });
  try {
    await check();
  } finally {
    if (!wasOn) await send(founder, "put", `/api/admin/features/${feature}`, { enabled: false });
  }
}

for (const sidebar of ["shown", "put away"]) {
  test(`what arrives behind an expanded call is seen once it is small, the sidebar ${sidebar}`, async ({
    page,
  }) => {
    // A microphone that hears nothing, in whichever engine this is. Of the kind
    // rather than the one object, which WebKit may let go of and make again.
    await page.addInitScript(() => {
      if (!navigator.mediaDevices) return;
      MediaDevices.prototype.getUserMedia = async () =>
        new AudioContext().createMediaStreamDestination().stream;
    });
    if (sidebar === "put away") {
      await page.addInitScript(() => localStorage.setItem("baraza-sidebar-hidden", "true"));
    }
    await withFeature("calls", async () => {
      const { room, opened, open } = await covered(page, `behind-call-${sidebar.slice(0, 3)}`);
      await page.setViewportSize({ width: 1280, height: 720 });
      await open();
      await opened;
      await expect(page.getByRole("button", { name: "Show the sidebar" })).toBeVisible({
        visible: sidebar === "put away",
      });
      const webrtc = await page.evaluate(() => typeof RTCPeerConnection === "function");
      test.skip(!webrtc, "this engine build has no WebRTC");

      await page.getByRole("button", { name: "Start a call" }).click();
      const call = page.locator("[data-call-window]");
      await call.getByRole("button", { name: "Expand" }).click();
      await arrivesUnseen(page, room.id);
      await call.getByRole("button", { name: "Make smaller" }).click();
      await nowSeen(room.id);

      // In a corner of a wide screen it hides nothing that matters.
      await sendBriefly(room.id, "beside the call");
      await expect(page.getByText("beside the call", { exact: true })).toBeInViewport();
      await nowSeen(room.id);

      // On a phone it lies over the end of the list, and hides what is there.
      await page.setViewportSize({ width: 390, height: 844 });
      await sendBriefly(room.id, "under the call");
      await expect(page.getByText("under the call", { exact: true })).toBeAttached();
      await page.waitForTimeout(untilTold);
      expect(await seen(room.id)).toBe(false);
      await page.setViewportSize({ width: 1280, height: 720 });
      await nowSeen(room.id);
      await call.getByRole("button", { name: "Leave", exact: true }).click();
    });
  });
}

test("on a phone, what arrives behind a new channel's form is seen once it is closed", async ({
  page,
}) => {
  const { room, opened, open } = await covered(page, "behind-form");
  await open();
  await opened;
  await page.keyboard.press("ControlOrMeta+k");
  await page.getByRole("dialog").getByRole("textbox").fill("new channel");
  await page.keyboard.press("Enter");
  const form = page
    .getByRole("complementary")
    .filter({ has: page.locator("form") })
    .last();
  await expect(form).toBeInViewport();
  await arrivesUnseen(page, room.id);
  await form.getByRole("button", { name: "Cancel" }).click();
  await nowSeen(room.id);
});

test("on a phone, a message is seen as it arrives, with a notice showing", async ({ page }) => {
  const { room, open } = await covered(page, "in-sight");
  await open("?at=%24nothing");
  const notice = page.getByText("That message is no longer here");
  await expect(notice).toBeVisible();
  await sendBriefly(room.id, "in front of them");
  await expect(page.getByText("in front of them", { exact: true })).toBeInViewport();
  await nowSeen(room.id);
  await expect(notice).toBeVisible();
});

test("on a phone, one reminder at the foot of the page hides nothing, and three do", async ({
  page,
}) => {
  // A short name, so that the line to write in is one line, and the list longest.
  const { room, opened, open } = await covered(page, "r");
  await open();
  await opened;
  // As the live connection says that an event is about to begin.
  const remind = (minutes: number) =>
    page.evaluate((before) => {
      const detail = { event: "1", title: "Meeting", startsAt: "", minutes: before, online: false };
      dispatchEvent(new CustomEvent("baraza:event-reminder", { detail }));
    }, minutes);
  const reminders = page.getByRole("status").filter({ hasText: "Meeting" });
  await remind(10);
  await expect(reminders).toHaveCount(1);
  await sendBriefly(room.id, "above the reminder");
  await expect(page.getByText("above the reminder", { exact: true })).toBeInViewport();
  await nowSeen(room.id);

  await remind(20);
  await remind(30);
  await expect(reminders).toHaveCount(3);
  await arrivesUnseen(page, room.id);
  for (let left = 2; left >= 0; left -= 1) {
    await reminders.last().getByRole("button", { name: "Close" }).click();
    await expect(reminders).toHaveCount(left);
  }
  await nowSeen(room.id);
});

test("what arrives behind an engagement's other tab is seen on going back", async ({ page }) => {
  await withFeature("directory", async () => {
    const profile = { visibility: "public", acceptsEnquiries: true };
    await send(keeper, "put", "/api/directory/me", profile);
    const enquiry = await send(founder, "post", `/api/directory/profiles/${person}/enquiries`, {
      subject: "Posters",
      body: "Ten of them.",
    });
    const engagement = await send(keeper, "post", `/api/directory/enquiries/${enquiry.id}/accept`);
    const opened = marked(page, engagement.roomId);
    await page.goto(`/directory/engagements/${engagement.id}`);
    await opened;
    // Longer than the screen, so that coming back has somewhere to scroll.
    for (let n = 0; n < 40; n += 1) {
      await send(keeper, "post", `/api/rooms/${engagement.roomId}/messages`, { body: `line ${n}` });
    }
    await expect(page.getByText("line 39", { exact: true })).toBeInViewport();
    await page.getByRole("tab", { name: "Proposal" }).click();
    await arrivesUnseen(page, engagement.roomId);
    await page.getByRole("tab", { name: "Conversation" }).click();
    await nowSeen(engagement.roomId);
    await expect(page.getByText("behind it", { exact: true })).toBeInViewport();
  });
});

test("somebody only looking in sends no read mark", async ({ page }) => {
  const room = await channel(keeper, "looking-in", "public");
  await send(keeper, "post", `/api/rooms/${room.id}/messages`, { body: "for all to read" });
  const marks: string[] = [];
  page.on("request", (request) => {
    if (/\/read$/.test(request.url())) marks.push(request.url());
  });
  await page.goto(`/rooms/${room.id}`);
  await expect(page.getByText("for all to read", { exact: true })).toBeVisible();
  await page.waitForTimeout(untilTold);
  expect(marks).toEqual([]);
});

test("a message that goes once read says so, and when at the latest", async ({ page }) => {
  const room = await channel(founder, "sooner", "public");
  const { id } = await send(founder, "post", `/api/rooms/${room.id}/messages`, { body: "briefly" });
  await send(keeper, "post", `/api/rooms/${room.id}/join`);
  for (const lifetime of [{ kind: "after_sending", seconds: 3600 * 5 }, { kind: "once_seen" }]) {
    await send(founder, "put", `/api/rooms/${room.id}/messages/${id}/lifetime`, lifetime);
  }
  await page.goto(`/rooms/${room.id}`);
  await expect(page.getByText("Goes when read, 5h left")).toBeVisible();
});

test("the reason is as wide as the question", async ({ page }) => {
  const room = await channel(keeper, "wide");
  await share(keeper, room.id, `secret-wide-${run}.pdf`, document(1 * megabyte));
  await page.goto(`/storage?by=conversation&of=${room.id}`);
  await files(page).getByRole("checkbox").check();
  await remove(page).click();
  // The button ends where the room for words does, once the question has
  // finished growing to its size.
  await expect
    .poll(async () => {
      const reason = (await why(page).boundingBox())!;
      const button = (await question(page).getByRole("button", { name: "Delete" }).boundingBox())!;
      return Math.abs(reason.x + reason.width - (button.x + button.width));
    })
    .toBeLessThan(3);
});

test("a file already gone is not said to be kept somewhere else", async ({ page }) => {
  const room = await channel(keeper, "gone");
  const one = await share(keeper, room.id, `secret-one-${run}.pdf`, document(3 * megabyte));
  const two = await share(keeper, room.id, `secret-two-${run}.pdf`, document(2 * megabyte));
  await share(keeper, room.id, `secret-three-${run}.pdf`, document(1 * megabyte));

  await page.goto(`/storage?by=conversation&of=${room.id}`);
  const rows = files(page).getByRole("listitem");
  await rows.first().getByRole("checkbox").check();
  await remove(page).click();
  await send(keeper, "delete", `/api/attachments/${one}`);
  await why(page).fill("too large");
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("This file was already gone.")).toBeVisible();
  await expect(page.getByText("still kept somewhere else")).toHaveCount(0);
  await expect(rows).toHaveCount(2);

  // Among others it is named, and they are counted without it.
  for (const box of await rows.getByRole("checkbox").all()) await box.check();
  await remove(page).click();
  await send(keeper, "delete", `/api/attachments/${two}`);
  await why(page).fill("too large");
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("File removed. 1.0 MB freed.")).toBeVisible();
  await expect(main(page).getByRole("alert")).toHaveText(
    "Name hidden, Document, 2.0 MB: This file was already gone.",
  );
});

test("somebody who does not administer the baraza is told so", async ({ page, baseURL }) => {
  const theirs = await asKeeper(page, baseURL!);
  await theirs.goto("/storage");
  await expect(theirs.getByRole("alert")).toContainText("server.configure");
  await expect(theirs.getByRole("tab")).toHaveCount(0);
  await theirs.context().close();
});

for (const colorScheme of ["light", "dark"] as const) {
  test(`the page passes the accessibility check on a phone, ${colorScheme}`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const room = await channel(keeper, `checked-${colorScheme}`);
    await share(keeper, room.id, `secret-${colorScheme}-${run}.pdf`, document(5 * megabyte));
    const fits = () =>
      page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
    await page.emulateMedia({ colorScheme });
    await page.goto("/storage");
    // Read with the pointer on it too, which changes what is behind the words.
    await main(page)
      .getByRole("link", { name: `#${room.name}` })
      .hover();
    expect(await violations(page), colorScheme).toEqual([]);
    expect(await fits()).toBe(true);
    await main(page)
      .getByRole("link", { name: `#${room.name}` })
      .click();
    await files(page).getByRole("checkbox").check();
    expect(await violations(page), `${colorScheme}, files`).toEqual([]);
    expect(await fits()).toBe(true);
    await remove(page).click();
    expect(await violations(page), `${colorScheme}, question`).toEqual([]);
  });
}
