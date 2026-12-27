import {
  type APIRequestContext,
  expect,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { violations } from "./axe.helpers";
import { png } from "./media.helpers";
import { asFounder } from "./stored-session";

/*
 * Settings, Files: what somebody has shared, what it takes, and deleting it.
 *
 * The account is shared with the other checks and has their files too, so the
 * files here are larger than any of those, and are looked for by name.
 */

const run = Date.now().toString(36);
const megabyte = 1024 * 1024;
const quota = 500 * megabyte;

let api: APIRequestContext;
let headers: Record<string, string>;
let room: { id: string; name: string };

async function send(method: "get" | "post" | "put" | "delete", path: string, data?: unknown) {
  const response = await api[method](path, { headers, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  const text = await response.text();
  return text ? JSON.parse(text) : undefined;
}

/** Deleted at the end, so that another run finds its own files the largest. */
const uploaded: string[] = [];

let made = 0;
/** A document of a given size, unlike any other. */
function document(size: number): Buffer {
  const start = `%PDF-1.4\n% ${run} ${(made += 1)}\n`;
  return Buffer.concat([Buffer.from(start), Buffer.alloc(size - start.length, 32)]);
}

async function upload(name: string, buffer: Buffer, roomId = room.id): Promise<string> {
  const response = await api.post(`/api/rooms/${roomId}/attachments`, {
    headers,
    multipart: { file: { name, mimeType: "application/octet-stream", buffer } },
  });
  expect(response.ok(), `${name} was refused: ${await response.text()}`).toBeTruthy();
  const { id } = (await response.json()) as { id: string };
  uploaded.push(id);
  return id;
}

async function share(name: string, buffer: Buffer, roomId = room.id) {
  const id = await upload(name, buffer, roomId);
  const sent = await send("post", `/api/rooms/${roomId}/messages`, {
    body: `${name} is here`,
    attachmentIds: [id],
  });
  return { id, eventId: sent.id as string };
}

const setQuota = (value: number) =>
  send("put", "/api/admin/settings/files.quota_per_person_bytes", { value: String(value) });
const used = async () => (await send("get", "/api/me/files?limit=1")).used as number;
const inMegabytes = (bytes: number) => `${(bytes / megabyte).toFixed(1)} MB`;

test.beforeAll(async ({ baseURL }) => {
  api = await playwrightRequest.newContext({ baseURL: baseURL! });
  headers = asFounder();
  const slug = `mine-${run}`;
  room = await send("post", "/api/rooms", { slug, name: slug, topic: "" });
  await setQuota(quota);
});

test.afterAll(async () => {
  // Some are gone, or are a cover, which stays.
  for (const id of uploaded) await api.delete(`/api/attachments/${id}`, { headers });
  await setQuota(0);
  await api.dispose();
});

const tab = (page: Page) => page.getByRole("tabpanel", { name: "Files" });
const row = (page: Page, name: string) => tab(page).getByRole("listitem").filter({ hasText: name });
const box = (page: Page, name: string) =>
  tab(page).getByRole("checkbox", { name: `Select ${name}`, exact: true });
const space = (page: Page, bytes: number) =>
  tab(page).getByText(`Your files use ${inMegabytes(bytes)} of ${inMegabytes(quota)}`);
const question = (page: Page) => page.getByRole("dialog");

const attach = (page: Page) => page.locator("[data-composer-menu]").getByRole("button").first();

async function visit(page: Page) {
  await page.goto("/settings?tab=files");
  await expect(tab(page).getByRole("listitem").first()).toBeVisible();
}

test("the largest is first, or the newest", async ({ page }) => {
  await share(`middle-${run}.pdf`, document(22 * megabyte));
  await share(`largest-${run}.pdf`, document(23 * megabyte));
  await share(`newest-${run}.pdf`, document(21 * megabyte));
  await visit(page);
  const names = tab(page).getByRole("listitem");
  for (const [at, name] of ["largest", "middle", "newest"].entries()) {
    await expect(names.nth(at)).toContainText(`${name}-${run}.pdf`);
  }
  await expect(names.first()).toContainText("23.0 MB");
  await expect(names.first()).toContainText(`#${room.name}`);

  await tab(page).getByRole("combobox", { name: "Order" }).click();
  await page.getByRole("option", { name: "Newest first" }).click();
  await expect(names.first()).toContainText(`newest-${run}.pdf`);

  await tab(page).getByRole("button", { name: "Photos", exact: true }).click();
  await expect(row(page, `newest-${run}.pdf`)).toHaveCount(0);
});

test("deleting two updates the space used, and the line where a file is attached", async ({
  page,
}) => {
  const [one, two] = [`one-${run}.pdf`, `two-${run}.pdf`];
  await share(one, document(2 * megabyte));
  await share(two, document(3 * megabyte));
  const before = await used();

  // From where somebody finds that they are short of it, by keyboard.
  await page.goto(`/rooms/${room.id}`);
  await attach(page).click();
  const line = page.getByRole("link", { name: /^Your files use/ });
  await expect(line).toHaveText(`Your files use ${inMegabytes(before)} of ${inMegabytes(quota)}`);
  await line.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/settings\?tab=files/);
  await expect(space(page, before)).toBeVisible();

  await box(page, one).focus();
  await page.keyboard.press("Space");
  await box(page, two).check();
  await expect(tab(page).getByText("2 files selected")).toBeVisible();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  await expect(question(page)).toHaveAccessibleName("Delete 2 files?");
  await expect(question(page)).toContainText("This frees 5.0 MB.");
  await expect(question(page)).toContainText("The messages stay.");
  await expect(question(page)).not.toContainText("Other barazas");
  await question(page).getByRole("button", { name: "Delete" }).click();

  await expect(question(page)).toHaveCount(0);
  await expect(page.getByText("2 files removed")).toBeVisible();
  await expect(row(page, one)).toHaveCount(0);
  await expect(row(page, two)).toHaveCount(0);
  await expect(space(page, before - 5 * megabyte)).toBeVisible();
  await expect(tab(page).getByRole("region", { name: "Your files" })).toBeFocused();

  await page.goto(`/rooms/${room.id}`);
  await expect(page.getByText(`${one} is here`)).toBeVisible();
  await attach(page).click();
  await expect(line).toHaveText(
    `Your files use ${inMegabytes(before - 5 * megabyte)} of ${inMegabytes(quota)}`,
  );
});

test("what could not be deleted stays selected, and can be tried again", async ({ page }) => {
  const names = ["stuck", "loose", "stuck-too"].map((name) => `${name}-${run}.pdf`);
  const ids: string[] = [];
  for (const name of names) ids.push((await share(name, document(4 * megabyte))).id);
  await visit(page);
  const refuse = (route: import("@playwright/test").Route) =>
    route.request().method() === "DELETE"
      ? route.fulfill({ status: 500, json: { message: "the disk is full" } })
      : route.continue();
  for (const at of [0, 2]) await page.route(`**/api/attachments/${ids[at]}`, refuse);

  for (const name of names) await box(page, name).check();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(question(page).getByRole("alert")).toHaveText(
    "2 files could not be deleted. They are still selected, so you can try again.",
  );
  // Which ones, and what they alone would free.
  for (const at of [0, 2]) await expect(question(page)).toContainText(names[at]!);
  await expect(question(page)).not.toContainText(names[1]!);
  await expect(question(page)).toContainText("This frees 8.0 MB.");
  await question(page).getByRole("button", { name: "Cancel" }).click();
  await expect(row(page, names[1]!)).toHaveCount(0);
  for (const at of [0, 2]) await expect(box(page, names[at]!)).toBeChecked();

  await page.unrouteAll();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(row(page, names[0]!)).toHaveCount(0);
  await expect(row(page, names[2]!)).toHaveCount(0);
});

test("what can no longer be deleted says why, and is not kept selected", async ({ page }) => {
  const [waiting, loose] = [`waiting-to-go-${run}.pdf`, `loose-end-${run}.pdf`];
  const id = await upload(waiting, document(4 * megabyte));
  await upload(loose, document(4 * megabyte));
  await visit(page);
  await box(page, waiting).check();
  await box(page, loose).check();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  const plan = await send("post", `/api/rooms/${room.id}/scheduled`, {
    body: `waiting ${run}`,
    sendAt: new Date(Date.now() + 86_400_000).toISOString(),
    attachments: [id],
  });
  await question(page).getByRole("button", { name: "Delete" }).click();

  const problem = tab(page).getByRole("alert");
  await expect(problem).toContainText(waiting);
  await expect(problem).toContainText("This file is on a message that is waiting to be sent.");
  await expect(problem).not.toContainText("try again");
  await expect(question(page)).toHaveCount(0);
  await expect(row(page, loose)).toHaveCount(0);
  await expect(row(page, waiting).getByRole("checkbox")).toHaveCount(0);
  await expect(tab(page).getByText("1 file selected")).toHaveCount(0);
  await send("delete", `/api/me/scheduled/${plan.id}`);
});

test("a file marked sensitive is named, and shown only when asked", async ({ page }) => {
  const [here, left] = [`covered-${run}.png`, `covered-left-${run}.png`];
  const away = await send("post", "/api/rooms", {
    slug: `away-${run}`,
    name: `away-${run}`,
    topic: "",
    visibility: "private",
  });
  const shades: [string, string, [number, number, number]][] = [
    [here, room.id, [200, 20, 20]],
    [left, away.id, [20, 200, 20]],
  ];
  for (const [name, roomId, shade] of shades) {
    const picture = Buffer.concat([png(shade), Buffer.alloc(17 * megabyte, 1)]);
    const { id } = await share(name, picture, roomId);
    await send("put", `/api/attachments/${id}/sensitive`, { sensitive: true });
  }
  await send("post", `/api/rooms/${away.id}/leave`);

  await visit(page);
  await expect(row(page, here)).toContainText("Marked sensitive");
  await expect(row(page, here)).toContainText("Click to show");
  await expect(row(page, here).locator("img")).toHaveCount(0);
  // Where it cannot be opened, nothing says that it can.
  await expect(row(page, left)).toContainText("Marked sensitive");
  await expect(row(page, left)).not.toContainText("Click to show");
  await expect(row(page, left).locator("img")).toHaveCount(0);

  await row(page, here)
    .getByRole("button", { name: /Click to show/ })
    .click();
  await expect(row(page, here).locator("img")).toBeVisible();
  await expect(row(page, here)).not.toContainText("Click to show");
});

test("files of the same name are told apart, and a long question names them all", async ({
  page,
}) => {
  const name = `same-${run}.pdf`;
  const other = await send("post", "/api/rooms", { slug: `other-${run}`, name: `other-${run}` });
  await share(name, document(3 * 1024));
  await share(name, document(4 * 1024));
  await share(name, document(5000), other.id);
  const names: string[] = [];
  for (let n = 1; n <= 9; n += 1) {
    names.push(`${n} minutes of the committee meeting before the wedding ${run}.pdf`);
    await share(names.at(-1)!, document(2000 + n));
  }
  await visit(page);
  await tab(page).getByRole("combobox", { name: "Order" }).click();
  await page.getByRole("option", { name: "Newest first" }).click();
  await expect(row(page, names[0]!)).toBeVisible();
  await expect(box(page, `${name}, #other-${run}`)).toBeVisible();
  await expect(box(page, `${name}, #${room.name}, 3 KB`)).toBeVisible();
  await expect(box(page, `${name}, #${room.name}, 4 KB`)).toBeVisible();

  for (const each of names) await box(page, each).check();
  await box(page, `${name}, #other-${run}`).check();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  const list = question(page).getByRole("list");
  await expect(list.getByRole("listitem")).toHaveCount(10);
  await expect(list).toContainText(`${name}, #other-${run}`);
  // Reached with the keyboard, being more than fits.
  await list.focus();
  await page.keyboard.press("End");
  await expect(list.getByRole("listitem").last()).toBeInViewport({ ratio: 0.9 });
  expect(await violations(page)).toEqual([]);
});

test("stopping part way leaves the rest", async ({ page }) => {
  const names = ["going", "staying"].map((name) => `${name}-${run}.pdf`);
  const ids: string[] = [];
  for (const name of names) ids.push((await share(name, document(4 * megabyte))).id);
  await visit(page);
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  const asked: string[] = [];
  await page.route("**/api/attachments/*", async (route) => {
    if (route.request().method() === "DELETE") {
      asked.push(route.request().url());
      await held;
    }
    await route.continue();
  });
  // Whichever comes first in the list is the one that goes.
  for (const name of names) await box(page, name).check();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(question(page)).toContainText("Deleting 1 of 2");
  await question(page).getByRole("button", { name: "Cancel" }).click();
  release();
  await expect(page.getByText("Document removed")).toBeVisible();
  await expect(tab(page).getByText("1 file selected")).toBeVisible();
  expect(asked).toHaveLength(1);
});

test("a copy frees nothing until every copy goes", async ({ page }) => {
  const [one, two] = [`copy-one-${run}.pdf`, `copy-two-${run}.pdf`];
  const same = document(6 * megabyte);
  await share(one, same);
  const { id: kept } = await share(two, same);
  await visit(page);
  const ask = () => tab(page).getByRole("button", { name: "Delete", exact: true }).click();

  await box(page, one).check();
  await ask();
  await expect(question(page)).toHaveAccessibleName("Delete this document?");
  await expect(question(page)).toContainText("You sent this file more than once");
  await expect(question(page)).not.toContainText("This frees");
  await page.keyboard.press("Escape");

  await box(page, two).check();
  await ask();
  await expect(question(page)).toContainText("This frees 6.0 MB.");
  await expect(question(page)).not.toContainText("more than once");

  // With one gone, the other is the last.
  await page.route(`**/api/attachments/${kept}`, (route) => route.abort());
  await question(page).getByRole("button", { name: "Delete" }).click();
  await expect(question(page).getByRole("alert")).toHaveText(/^1 file could not be deleted/);
  await expect(question(page)).toContainText(two);
  await expect(question(page)).not.toContainText(one);
  await expect(question(page)).toContainText("This frees 6.0 MB.");
  await expect(question(page)).not.toContainText("more than once");
});

test("the list reads on, and says where other barazas have a copy", async ({ page }) => {
  // Seven files in pages of three, on a channel that others share.
  for (let n = 1; n <= 7; n += 1) await share(`paged-${n}-${run}.pdf`, document(19 * megabyte + n));
  await page.route(/\/api\/me\/files\?/, async (route) => {
    const response = await route.fetch({ url: `${route.request().url()}&limit=3` });
    const answer = await response.json();
    for (const file of answer.files) file.shared = true;
    await route.fulfill({ response, json: answer });
  });
  await visit(page);
  for (let n = 1; n <= 7; n += 1) await expect(row(page, `paged-${n}-${run}.pdf`)).toHaveCount(1);

  await box(page, `paged-1-${run}.pdf`).check();
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  await expect(question(page)).toContainText("Other barazas may keep their copy.");
});

test("each file says where it stands, and leads there", async ({ page }) => {
  await upload(`unsent-${run}.pdf`, document(11 * megabyte));
  const later = await upload(`later-${run}.pdf`, document(12 * megabyte));
  await send("post", `/api/rooms/${room.id}/scheduled`, {
    body: `for later ${run}`,
    sendAt: new Date(Date.now() + 86_400_000).toISOString(),
    attachments: [later],
  });
  const starts = Date.now() + 7 * 86_400_000;
  const event = await send("post", "/api/events", {
    title: `Party ${run}`,
    kind: "meetup",
    visibility: "public",
    timeZone: "Africa/Dar_es_Salaam",
    startsAt: new Date(starts).toISOString(),
    endsAt: new Date(starts + 3_600_000).toISOString(),
  });
  const cover = await upload(
    `cover-${run}.png`,
    Buffer.concat([png([90, 40, 160]), Buffer.alloc(13 * megabyte, 1)]),
    event.id,
  );
  await send("put", `/api/events/${event.id}/cover`, { attachmentId: cover });
  const secret = await share(`secret-${run}.pdf`, document(14 * megabyte));
  await send(
    "put",
    `/api/rooms/${room.id}/messages/${encodeURIComponent(secret.eventId)}/lifetime`,
    { kind: "once_seen" },
  );
  const hidden = await send("post", "/api/rooms", {
    slug: `left-${run}`,
    name: `left-${run}`,
    topic: "",
    visibility: "private",
  });
  await share(`left-${run}.pdf`, document(15 * megabyte), hidden.id);
  await send("post", `/api/rooms/${hidden.id}/leave`);

  await visit(page);
  await expect(row(page, `unsent-${run}.pdf`)).toContainText("Not sent yet");
  await expect(box(page, `unsent-${run}.pdf`)).toBeVisible();

  // Its size and its type, and nothing to press but the box.
  const disappearing = row(page, "On a message that disappears once read");
  await expect(disappearing).toContainText("Document");
  await expect(disappearing).toContainText("14.0 MB");
  await expect(disappearing.getByRole("button")).toHaveCount(0);
  await expect(
    disappearing.getByRole("checkbox", { name: "Select Document, 14.0 MB" }),
  ).toBeVisible();
  await expect(tab(page)).not.toContainText(`secret-${run}`);

  // Named without its conversation, which may no longer be seen.
  const left = row(page, `left-${run}.pdf`);
  await expect(left).toContainText("In a conversation you have left");
  await expect(left).not.toContainText(`#left-${run}`);
  await expect(left.getByRole("button")).toHaveCount(0);
  await expect(left.getByRole("checkbox")).toBeVisible();
  expect(await violations(page)).toEqual([]);

  const scheduled = row(page, `later-${run}.pdf`);
  await expect(scheduled).toContainText("In a scheduled message");
  await expect(scheduled.getByRole("checkbox")).toHaveCount(0);
  await scheduled.getByRole("button", { name: /^View/ }).click();
  const waiting = page.getByRole("dialog", { name: "Scheduled messages" });
  await expect(waiting).toContainText(`for later ${run}`);
  await waiting.getByRole("button", { name: "Cancel message" }).click();
  await page
    .getByRole("dialog", { name: "Cancel this scheduled message?" })
    .getByRole("button", { name: "Cancel message" })
    .click();
  await expect(waiting).toContainText("Nothing is waiting to be sent.");
  await waiting.getByRole("button", { name: "Close" }).click();
  await expect(scheduled).toContainText("Not sent yet");

  await expect(row(page, `cover-${run}.png`)).toContainText("Event cover");
  await expect(row(page, `cover-${run}.png`).getByRole("checkbox")).toHaveCount(0);
  await row(page, `cover-${run}.png`)
    .getByRole("link", { name: /^Open event/ })
    .click();
  await expect(page).toHaveURL(new RegExp(`/events/${event.id}`));
});

test("a file opens here, and its message where it was sent", async ({ page }) => {
  const name = `shown-${run}.png`;
  await share(name, Buffer.concat([png([20, 110, 90]), Buffer.alloc(16 * megabyte, 1)]));
  await visit(page);
  await row(page, name).getByRole("button", { name }).first().click();
  await expect(page.getByRole("dialog").getByRole("img", { name })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await row(page, name)
    .getByRole("button", { name: /^Go to message/ })
    .click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${room.id}`));
  // Exactly, as a message that has just come is also announced.
  await expect(page.getByText(`${name} is here`, { exact: true })).toBeInViewport();
});

test("small pictures wait where nothing downloads by itself", async ({ page }) => {
  const name = `waiting-${run}.png`;
  await share(name, Buffer.concat([png([110, 20, 90]), Buffer.alloc(17 * megabyte, 1)]));
  await visit(page);
  await expect(row(page, name).locator("img")).toBeVisible();

  await page.addInitScript(() => localStorage.setItem("baraza.media.loading", "never"));
  const asked: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/api/attachments/")) asked.push(request.url());
  });
  await visit(page);
  await expect(row(page, name)).toBeVisible();
  await expect(row(page, name).locator("img")).toHaveCount(0);
  expect(asked).toEqual([]);
});

test("the open tab is in sight, whatever changes", async ({ page }) => {
  await share(`turned-${run}.pdf`, document(1 * megabyte));
  await page.setViewportSize({ width: 740, height: 360 });
  await visit(page);
  const own = page.getByRole("tab", { name: "Files" });
  await expect(own).toBeInViewport({ ratio: 1 });
  // The phone is turned upright.
  await page.setViewportSize({ width: 360, height: 740 });
  await expect(own).toBeInViewport({ ratio: 0.9 });
  // The words grow, as when their font arrives.
  await page.addStyleTag({ content: '[role="tab"] { letter-spacing: 0.2em }' });
  await expect(own).toBeInViewport({ ratio: 0.9 });
  // Another opens by its address, and the back button returns to this one.
  await page.getByRole("tab", { name: "Profile" }).evaluate((tab: HTMLElement) => tab.click());
  await expect(page.getByRole("tab", { name: "Profile" })).toBeInViewport({ ratio: 0.9 });
  await page.goBack();
  await expect(own).toBeInViewport({ ratio: 0.9 });
});

test("the tab passes the accessibility check, light and dark, with a question open", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await share(`checked-${run}.pdf`, document(18 * megabyte));
  await visit(page);
  // Its tab is in sight, though there are more than fit.
  await expect(page.getByRole("tab", { name: "Files" })).toBeInViewport({ ratio: 0.9 });
  await box(page, `checked-${run}.pdf`).check();
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    expect(await violations(page), colorScheme).toEqual([]);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
    true,
  );
  await tab(page).getByRole("button", { name: "Delete", exact: true }).click();
  expect(await violations(page)).toEqual([]);
});
