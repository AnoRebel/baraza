import { randomInt } from "node:crypto";

import AxeBuilder from "@axe-core/playwright";
import {
  type APIRequestContext,
  expect,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { png, wav } from "./media.helpers";
import { asFounder } from "./stored-session";

import { pastIntroductions } from "./introductions";

/*
 * The media and files shared in a conversation, opened beside it.
 *
 * Channels of this file's own for each engine, and one sign-in for each of the
 * two people in them.
 */

const password = "correct horse battery staple";
const neighbour = "neighbour";
const run = Date.now().toString(36);

let outside: APIRequestContext;
let founder: Record<string, string>;
let somebodyElse: Record<string, string>;

interface Channel {
  id: string;
  name: string;
}
/** Everything the checks look at, with 150 messages said since. */
let channel: Channel;
let threadRoot: string;

async function send(
  method: "post" | "put" | "delete",
  path: string,
  data?: unknown,
  headers = founder,
) {
  const response = await outside[method](path, { headers, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  return (await response.text()) ? response.json() : undefined;
}

const pdf = () => Buffer.from("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n");

async function upload(room: Channel, name: string, buffer: Buffer, headers = founder) {
  const response = await outside.post(`/api/rooms/${room.id}/attachments`, {
    headers,
    multipart: { file: { name, mimeType: "application/octet-stream", buffer } },
  });
  expect(response.ok(), `${name} was refused: ${await response.text()}`).toBeTruthy();
  return (await response.json()) as { id: string };
}

/** Shares files on one message, and answers which. */
async function share(
  room: Channel,
  body: string,
  files: [string, Buffer][],
  { root, headers = founder }: { root?: string; headers?: Record<string, string> } = {},
) {
  const attachmentIds: string[] = [];
  for (const [name, buffer] of files) {
    attachmentIds.push((await upload(room, name, buffer, headers)).id);
  }
  const path = root ? `threads/${encodeURIComponent(root)}/replies` : "messages";
  const sent = await send(
    "post",
    `/api/rooms/${room.id}/${path}`,
    { body, attachmentIds },
    headers,
  );
  return { id: sent.id as string, attachmentIds };
}

async function newChannel(name: string): Promise<Channel> {
  const slug = `${name}-${test.info().project.name}-${Date.now().toString(36)}`;
  const made = await send("post", "/api/rooms", { slug, name: slug, topic: "Things shared" });
  await send("post", `/api/rooms/${made.id}/join`, {}, somebodyElse);
  return made;
}

test.beforeAll(async ({ baseURL }, testInfo) => {
  testInfo.setTimeout(120_000);
  outside = await playwrightRequest.newContext({ baseURL: baseURL! });
  const signIn = async (username: string) => {
    const signedIn = await outside.post("/api/auth/signin", { data: { username, password } });
    return signedIn.ok() ? { Authorization: `Bearer ${(await signedIn.json()).token}` } : undefined;
  };
  founder = asFounder();
  let other = await signIn(neighbour);
  if (!other) {
    await outside.post("/api/auth/register", { data: { username: neighbour, password } });
    other = await signIn(neighbour);
  }
  expect(other, "the other person could not sign in").toBeTruthy();
  somebodyElse = other!;

  channel = await newChannel("files");
  threadRoot = (await share(channel, `${run} what does the venue look like?`, [])).id;
  await share(channel, `${run} the poster`, [["poster.png", png([200, 60, 40])]]);
  await share(channel, `${run} the budget`, [["budget.pdf", pdf()]]);
  await share(channel, `${run} the song`, [["song.wav", wav()]]);
  await share(channel, `${run} the venue`, [["venue.png", png([40, 90, 200])]], {
    root: threadRoot,
  });
  for (let n = 1; n <= 150; n += 1) await share(channel, `${run} said since ${n}`, []);
});

test.afterAll(() => outside?.dispose());

const opener = (page: Page) =>
  page.locator("header").getByRole("button", { name: "Media and files", exact: true });
const panel = (page: Page) => page.getByRole("complementary", { name: "Media and files" });
const viewer = (page: Page) => page.getByRole("dialog");
/** A file's own button, which opens it, rather than the one for its options. */
const file = (page: Page, name: string) =>
  panel(page).getByRole("listitem").getByRole("button", { name }).first();
const gone = (page: Page) => page.getByText("That message is no longer here");

async function visit(page: Page, room = channel) {
  await page.goto(`/rooms/${room.id}`);
  await page.getByRole("textbox", { name: /message/i }).waitFor();
}

async function openPanel(page: Page, room = channel) {
  await visit(page, room);
  // On a phone it is in the conversation's menu.
  if ((page.viewportSize()?.width ?? 1280) < 768) {
    await page.locator("[data-conversation-menu]").click();
    await page.getByRole("menuitem", { name: "Media and files" }).click();
  } else {
    await opener(page).click();
  }
  await expect(panel(page)).toBeFocused();
}

async function choose(page: Page, name: string, item: string) {
  await panel(page)
    .getByRole("button", { name: `Options for ${name}` })
    .click();
  await page.getByRole("menuitem", { name: item }).click();
}

const filter = (page: Page, name: string) =>
  panel(page)
    .getByRole("group", { name: "Type of file" })
    .getByRole("button", { name, exact: true });

async function violations(page: Page) {
  // Colours part way through a fade are not the colours anybody reads.
  await page.waitForTimeout(400);
  const found = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
    .analyze();
  return found.violations.map(({ id, nodes }) => `${id}: ${nodes.map((n) => n.target).join(", ")}`);
}

test("each type shows its own files", async ({ page }) => {
  await openPanel(page);
  for (const name of ["poster.png", "venue.png", "budget.pdf", "song.wav"]) {
    await expect(file(page, name)).toBeVisible();
  }
  const status = panel(page).getByRole("status").first();
  await expect(status).toHaveText("All: 4 shown");

  for (const [type, names] of [
    ["Photos", ["poster.png", "venue.png"]],
    ["Audio", ["song.wav"]],
    ["Documents", ["budget.pdf"]],
  ] as const) {
    await filter(page, type).click();
    await expect(filter(page, type)).toHaveAttribute("aria-pressed", "true");
    await expect(status).toHaveText(`${type}: ${names.length} shown`);
    for (const name of names) await expect(file(page, name)).toBeVisible();
    await expect(panel(page).getByRole("listitem")).toHaveCount(names.length);
  }

  await filter(page, "Videos").click();
  await expect(status).toHaveText("No videos here yet");
});

test("a late answer does not land under another type", async ({ page }) => {
  await openPanel(page);
  await expect(file(page, "poster.png")).toBeVisible();

  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(/\/files\?type=photos/, async (route) => {
    await held;
    await route.continue().catch(() => {});
  });
  await filter(page, "Photos").click();
  await filter(page, "Audio").click();
  await expect(file(page, "song.wav")).toBeVisible();
  const answered = page.waitForResponse(/\/files\?type=photos/);
  release();
  await answered;
  await expect(panel(page).getByRole("listitem")).toHaveCount(1);
});

test("a file opens in the viewer, and the keyboard finds its way back", async ({ page }) => {
  await openPanel(page);
  const tile = file(page, "poster.png");
  await tile.focus();
  await page.keyboard.press("Enter");
  await expect(viewer(page).getByRole("img", { name: "poster.png" })).toBeVisible();

  // The same menu there, and Escape closes one thing at a time.
  await viewer(page).getByRole("button", { name: "Options for poster.png" }).click();
  await expect(page.getByRole("menuitem")).toHaveText([
    "Go to message",
    "Reply",
    "Download",
    "Delete photo",
  ]);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toHaveCount(0);
  await expect(viewer(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(viewer(page)).toHaveCount(0);
  await expect(tile).toBeFocused();

  await page.keyboard.press("Escape");
  await expect(panel(page)).toHaveCount(0);
  await expect(opener(page)).toBeFocused();
});

test("what is not listed is explained, by keyboard as well", async ({ page }) => {
  await openPanel(page);
  const about = panel(page).getByRole("button", { name: "About this list" });
  await about.focus();
  await page.keyboard.press("Enter");
  const explanation = page.getByRole("dialog", { name: "About this list" });
  await expect(explanation).toHaveAccessibleDescription(/disappear once read are not listed/);
  await expect(explanation).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(explanation).toHaveCount(0);
  await expect(about).toBeFocused();
  await expect(panel(page)).toBeVisible();
});

test("going to a file's message shows it, far back as it is", async ({ page }) => {
  await openPanel(page);
  const said = page.getByText(`${run} the poster`, { exact: true });
  await expect(said).toHaveCount(0);
  await choose(page, "poster.png", "Go to message");
  await expect(said).toBeInViewport();
  await expect(panel(page)).toBeVisible();
});

test("on a phone the panel makes way for the message", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page);
  await choose(page, "poster.png", "Go to message");
  await expect(panel(page)).toHaveCount(0);
  await expect(page.getByText(`${run} the poster`, { exact: true })).toBeInViewport();
});

test("replying to a file opens its thread, ready to write in", async ({ page }) => {
  await openPanel(page);
  await choose(page, "poster.png", "Reply");
  const thread = page.getByRole("complementary", { name: "Thread" });
  await expect(thread.getByText(`${run} the poster`, { exact: true })).toBeVisible();
  await expect(thread.getByRole("textbox")).toBeFocused();
  await expect(panel(page)).toHaveCount(0);

  // And the other way about.
  await opener(page).click();
  await expect(panel(page)).toBeVisible();
  await expect(thread).toHaveCount(0);
});

test("a file sent in a thread opens that thread", async ({ page }) => {
  for (const item of ["Reply", "Go to message"]) {
    await openPanel(page);
    await choose(page, "venue.png", item);
    const thread = page.getByRole("complementary", { name: "Thread" });
    await expect(
      thread.getByText(`${run} what does the venue look like?`, { exact: true }),
    ).toBeVisible();
    await expect(thread.getByText(`${run} the venue`, { exact: true })).toBeVisible();
  }
});

test("the list follows the conversation", async ({ page }) => {
  const room = await newChannel("following");
  const first = await share(room, "first", [["first.png", png([10, 120, 60])]]);
  await openPanel(page, room);
  await expect(file(page, "first.png")).toBeVisible();

  const second = await share(room, "second", [["second.pdf", pdf()]], { headers: somebodyElse });
  await expect(file(page, "second.pdf")).toBeVisible();
  await expect(file(page, "first.png")).toBeVisible();

  const messages = `/api/rooms/${room.id}/messages`;
  await send("delete", `${messages}/${encodeURIComponent(second.id)}`, undefined, somebodyElse);
  await expect(file(page, "second.pdf")).toHaveCount(0);

  // One open in the viewer goes with its message.
  await file(page, "first.png").click();
  await expect(viewer(page).getByRole("img", { name: "first.png" })).toBeVisible();
  await send("delete", `${messages}/${encodeURIComponent(first.id)}`);
  await expect(viewer(page)).toHaveCount(0);
  await expect(gone(page)).toBeVisible();
  await expect(panel(page)).toBeFocused();
  await expect(panel(page).getByText("Nothing shared here yet")).toHaveCount(2);
});

test("a file whose message went without a word does not open", async ({ page }) => {
  // A message that runs out is not announced, so nothing tells the page.
  await page.routeWebSocket(/\/api\/live/, () => {});
  const room = await newChannel("quiet");
  const shared: Record<string, string> = {};
  for (const [name, colour] of [
    ["opened.png", [90, 90, 10]],
    ["answered.png", [10, 90, 90]],
    ["saved.png", [90, 10, 90]],
    ["sought.png", [40, 40, 40]],
  ] as const) {
    shared[name] = (await share(room, name, [[name, png([...colour])]])).id;
  }
  await openPanel(page, room);
  await expect(file(page, "opened.png")).toBeVisible();
  for (const id of Object.values(shared)) {
    await send("delete", `/api/rooms/${room.id}/messages/${encodeURIComponent(id)}`);
  }

  await file(page, "opened.png").click();
  await expect(gone(page)).toBeVisible();
  await expect(viewer(page)).toHaveCount(0);
  await expect(file(page, "opened.png")).toHaveCount(0);
  // Its tile has gone, so the keyboard is given the list.
  await expect(panel(page)).toBeFocused();

  await choose(page, "answered.png", "Reply");
  await expect(file(page, "answered.png")).toHaveCount(0);
  await expect(page.getByRole("complementary", { name: "Thread" })).toHaveCount(0);

  let saved = false;
  page.on("download", () => (saved = true));
  await choose(page, "saved.png", "Download");
  await expect(file(page, "saved.png")).toHaveCount(0);
  expect(saved).toBe(false);

  // Said afresh, not left over from the last.
  await expect(gone(page)).toHaveCount(0, { timeout: 15_000 });
  await choose(page, "sought.png", "Go to message");
  await expect(gone(page)).toBeVisible();
  await expect(file(page, "sought.png")).toHaveCount(0);
});

test("looking at a file reads nothing that was said around it", async ({ page }) => {
  const room = await newChannel("unread");
  const photo = await share(room, "the photo", [["photo.png", png([30, 60, 90])]]);
  await share(room, "another", [["another.png", png([90, 60, 30])]]);
  const reply = await share(room, "not for long", [], { root: photo.id, headers: somebodyElse });
  await send(
    "put",
    `/api/rooms/${room.id}/messages/${encodeURIComponent(reply.id)}/lifetime`,
    { kind: "after_seeing", seconds: 60 },
    somebodyElse,
  );
  await openPanel(page, room);
  await expect(file(page, "photo.png")).toBeVisible();

  // Nothing the viewer does brings the reply to the reader, so nothing asks for
  // its thread or says that it was seen.
  const asked: string[] = [];
  page.on("request", (request) => asked.push(new URL(request.url()).pathname));
  await file(page, "another.png").click();
  await expect(viewer(page).getByRole("img", { name: "another.png" })).toBeVisible();
  await page.keyboard.press("ArrowRight");
  await expect(viewer(page).getByRole("img", { name: "photo.png" })).toBeVisible();
  const saved = page.waitForEvent("download");
  await viewer(page).getByRole("link", { name: "Download" }).click();
  await saved;
  await page.keyboard.press("Escape");

  // Who is typing is asked every few seconds, whatever is open.
  const inRoom = asked.filter(
    (path) => path.startsWith(`/api/rooms/${room.id}/`) && !path.endsWith("/typing"),
  );
  expect(inRoom).toHaveLength(3);
  for (const path of inRoom) expect(path).toMatch(/\/files\/[0-9a-f-]+$/);
});

test("a file that could not be asked about stays", async ({ page }) => {
  await openPanel(page);
  const unsure = page.getByText("We couldn't check this file. Try again soon.");
  for (const status of [401, 429]) {
    await expect(unsure).toHaveCount(0, { timeout: 15_000 });
    await page.route(/\/files\/[0-9a-f-]+$/, (route) =>
      route.fulfill({ status, json: { message: "not now" } }),
    );
    await file(page, "poster.png").click();
    await expect(unsure).toBeVisible();
    await expect(viewer(page)).toHaveCount(0);
    await expect(file(page, "poster.png")).toBeFocused();
    await page.unroute(/\/files\/[0-9a-f-]+$/);
  }
  await expect(gone(page)).toHaveCount(0);
});

test("the viewer's own Download asks first as well", async ({ page }) => {
  await page.routeWebSocket(/\/api\/live/, () => {});
  const room = await newChannel("saving");
  const { id } = await share(room, "the photo", [["photo.png", png([30, 60, 90])]]);
  await openPanel(page, room);
  await file(page, "photo.png").click();
  await expect(viewer(page).getByRole("img", { name: "photo.png" })).toBeVisible();
  await send("delete", `/api/rooms/${room.id}/messages/${encodeURIComponent(id)}`);

  let saved = false;
  page.on("download", () => (saved = true));
  await viewer(page).getByRole("link", { name: "Download" }).click();
  await expect(gone(page)).toBeVisible();
  await expect(viewer(page)).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  expect(saved).toBe(false);
});

test("the viewer reads on, and counts only once it has everything", async ({ page }) => {
  test.setTimeout(90_000);
  const room = await newChannel("many");
  const names = Array.from({ length: 40 }, (_, n) => `note-${40 - n}.txt`);
  for (const name of [...names].reverse()) await share(room, name, [[name, Buffer.from(name)]]);
  // A first page longer than the panel, so that only the viewer asks for more.
  await page.setViewportSize({ width: 1280, height: 500 });
  await page.route(/\/api\/rooms\/[^/]+\/files\?/, (route) =>
    route.continue({ url: `${route.request().url()}&limit=20` }),
  );
  await openPanel(page, room);
  await expect(panel(page).getByRole("listitem")).toHaveCount(20);

  await file(page, names[0]!).click();
  const title = viewer(page).locator("header").first();
  await expect(title).toContainText(names[0]!);
  await expect(title).not.toContainText(" of ");
  // Not round to the end of what happens to have been read.
  await expect(viewer(page).getByRole("button", { name: "Previous attachment" })).toBeDisabled();
  await page.keyboard.press("ArrowLeft");
  await expect(title).toContainText(names[0]!);

  for (const name of names.slice(1)) {
    await expect(viewer(page).getByRole("button", { name: "Next attachment" })).toBeEnabled();
    await page.keyboard.press("ArrowRight");
    await expect(title).toContainText(name);
  }
  await expect(title).toContainText("40 of 40");
  await page.keyboard.press("ArrowRight");
  await expect(title).toContainText("1 of 40");
});

test("a late answer about one file leaves the next one open", async ({ page }) => {
  await page.routeWebSocket(/\/api\/live/, () => {});
  const room = await newChannel("late");
  await share(room, "stays", [["stays.png", png([30, 90, 60])]]);
  const leaving = await share(room, "leaves", [["leaves.png", png([90, 30, 60])]]);
  await openPanel(page, room);
  await expect(file(page, "leaves.png")).toBeVisible();
  await send("delete", `/api/rooms/${room.id}/messages/${encodeURIComponent(leaving.id)}`);

  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(`**/files/${leaving.attachmentIds[0]}`, async (route) => {
    await held;
    await route.continue();
  });
  await file(page, "leaves.png").click();
  const next = viewer(page).getByRole("button", { name: "Next attachment" });
  await next.focus();
  await page.keyboard.press("Enter");
  await expect(viewer(page).getByRole("img", { name: "stays.png" })).toBeVisible();

  release();
  await expect(gone(page)).toBeVisible();
  await expect(file(page, "leaves.png")).toHaveCount(0);
  await expect(viewer(page).getByRole("img", { name: "stays.png" })).toBeVisible();
  // The arrows go with the only other file, and the keyboard stays in here.
  await expect(next).toHaveCount(0);
  await expect(viewer(page)).toBeFocused();
});

test("an arrow that has come to the end keeps the keyboard", async ({ page }) => {
  const room = await newChannel("ends");
  const names = Array.from({ length: 12 }, (_, n) => `note-${12 - n}.txt`);
  for (const name of [...names].reverse()) await share(room, name, [[name, Buffer.from(name)]]);
  await page.setViewportSize({ width: 1280, height: 500 });
  // Never everything read, so the ends stay ends.
  await page.route(/\/api\/rooms\/[^/]+\/files\?/, (route) =>
    route.request().url().includes("after=")
      ? new Promise(() => {})
      : route.continue({ url: `${route.request().url()}&limit=11` }),
  );
  await openPanel(page, room);
  await file(page, names[1]!).click();
  const title = viewer(page).locator("header").first();
  await expect(title).toContainText(names[1]!);
  const previous = viewer(page).getByRole("button", { name: "Previous attachment" });
  await previous.focus();
  await page.keyboard.press("Enter");
  await expect(title).toContainText(names[0]!);
  await expect(previous).toBeDisabled();
  await expect(previous).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(title).toContainText(names[0]!);
});

test("a file marked sensitive meanwhile leaves the viewer's round", async ({ page }) => {
  const live: { send: (frame: string) => void }[] = [];
  await page.routeWebSocket(/\/api\/live/, (socket) => {
    // As for a page that was away when the server said so.
    socket.connectToServer().onMessage((frame) => {
      if (!String(frame).includes('"file.marked"')) socket.send(frame);
    });
    live.push(socket);
  });
  const room = await newChannel("meanwhile");
  const ids: Record<string, string> = {};
  for (const name of ["one.png", "two.png", "three.png", "four.png"]) {
    ids[name] = (await share(room, name, [[name, png([70, 70, 70])]])).attachmentIds[0]!;
  }
  await openPanel(page, room);
  await file(page, "four.png").click();
  const title = viewer(page).locator("header").first();
  await expect(title).toContainText("1 of 4");

  // Learnt when the conversation is read again, as it is by somebody told
  // that they have fallen too far behind.
  await send("put", `/api/attachments/${ids["three.png"]}/sensitive`, { sensitive: true });
  for (const socket of live) socket.send(JSON.stringify({ type: "resync", roomId: room.id }));
  await expect(title).toContainText("1 of 3", { timeout: 20_000 });
  await page.keyboard.press("ArrowRight");
  await expect(title).toContainText("two.png");

  // And when it is reached, if nothing said so before.
  await send("put", `/api/attachments/${ids["one.png"]}/sensitive`, { sensitive: true });
  await page.keyboard.press("ArrowRight");
  await expect(viewer(page).getByRole("img", { name: "one.png" })).toHaveCount(0);
  await expect(viewer(page)).toHaveCount(0);
  await expect(panel(page).getByRole("button", { name: /Marked sensitive/ })).toHaveCount(2);
});

test("a file marked sensitive stays covered until somebody asks", async ({ page }) => {
  const room = await newChannel("covered");
  const {
    attachmentIds: [id],
  } = await share(room, "careful", [["careful.png", png([120, 20, 20])]]);
  await share(room, "ordinary", [["ordinary.png", png([20, 120, 20])]]);
  await send("put", `/api/attachments/${id}/sensitive`, { sensitive: true });

  await openPanel(page, room);
  const cover = panel(page).getByRole("button", { name: /Marked sensitive/ });
  await expect(cover).toBeVisible();
  await expect(panel(page).getByText("careful.png")).toHaveCount(0);

  // The arrows of the viewer do not lead to it.
  await file(page, "ordinary.png").click();
  await expect(viewer(page).getByRole("img", { name: "ordinary.png" })).toBeVisible();
  await expect(viewer(page).getByRole("button", { name: "Next attachment" })).toHaveCount(0);
  await page.keyboard.press("Escape");

  await cover.click();
  await expect(viewer(page)).toHaveCount(0);
  await file(page, "careful.png").click();
  await expect(viewer(page).getByRole("img", { name: "careful.png" })).toBeVisible();
});

test("pages are read on, though the first does not fill the panel", async ({ page }) => {
  const room = await newChannel("pages");
  const names = Array.from({ length: 7 }, (_, n) => `paper-${n + 1}.pdf`);
  for (const name of names) await share(room, name, [[name, pdf()]]);
  // Two at a time, which leaves most of the panel empty.
  await page.route(/\/api\/rooms\/[^/]+\/files\?/, (route) =>
    route.continue({ url: `${route.request().url()}&limit=2` }),
  );
  await openPanel(page, room);
  await expect(panel(page).getByRole("listitem")).toHaveCount(names.length);
  await expect(panel(page).getByRole("status").first()).toHaveText("All: 7 shown");
});

test("a list that will not load says so plainly, and is tried again", async ({ page }) => {
  let broken = true;
  await page.route(/\/api\/rooms\/[^/]+\/files\?/, (route) =>
    broken
      ? route.fulfill({
          status: 500,
          json: { message: "relation is locked" },
        })
      : route.continue(),
  );
  await openPanel(page);
  await expect(panel(page).getByRole("alert")).toHaveText(
    "We couldn't load these files. Check your connection and try again.",
  );
  await expect(panel(page).getByText("relation is locked")).toBeHidden();
  await panel(page).getByText("More details").click();
  await expect(panel(page).getByText("relation is locked")).toBeVisible();
  expect(await violations(page)).toEqual([]);

  broken = false;
  await panel(page).getByRole("button", { name: "Try again" }).click();
  await expect(file(page, "poster.png")).toBeVisible();
  await expect(panel(page).getByRole("alert")).toHaveCount(0);
});

test("somebody removed from the channel is told so in place of its files", async ({
  browser,
  baseURL,
}) => {
  const room = await newChannel("removed");
  await share(room, "ours", [["ours.png", png([60, 60, 160])]]);

  const context = await browser.newContext({ baseURL: baseURL!, storageState: undefined });
  const page = await context.newPage();
  await page.goto("/signin");
  await page.getByLabel("Username or email").fill(neighbour);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await page.waitForURL((url) => !url.pathname.startsWith("/signin"));
  await page.getByRole("button", { name: /Search/ }).waitFor();
  await pastIntroductions(page);

  await openPanel(page, room);
  await file(page, "ours.png").click();
  await expect(viewer(page).getByRole("img", { name: "ours.png" })).toBeVisible();
  const me = await outside.get("/api/me", { headers: somebodyElse });
  await send("delete", `/api/rooms/${room.id}/members/${(await me.json()).id}`);
  await expect(panel(page).getByText("You are no longer in this conversation")).toBeVisible();
  await expect(file(page, "ours.png")).toHaveCount(0);
  await expect(viewer(page)).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  await context.close();
});

for (const [size, viewport] of [
  ["a phone", { width: 390, height: 844 }],
  ["a desktop", { width: 1280, height: 800 }],
] as const) {
  test(`the panel has no accessibility violations on ${size}`, async ({ page }) => {
    // Two full audits, which take their time on a busy machine.
    test.setTimeout(90_000);
    await page.setViewportSize(viewport);
    await openPanel(page);
    await expect(file(page, "poster.png")).toBeVisible();
    expect(await violations(page), "with files").toEqual([]);

    const small = await panel(page)
      .getByRole("button")
      .evaluateAll((all) =>
        all
          .filter((one) => {
            const { width, height } = one.getBoundingClientRect();
            return width < 44 || height < 44;
          })
          .map((one) => one.getAttribute("aria-label") ?? one.textContent),
      );
    expect(small, "too small for a finger").toEqual([]);

    await filter(page, "Videos").click();
    await expect(panel(page).getByRole("status").first()).toHaveText("No videos here yet");
    expect(await violations(page), "empty").toEqual([]);
  });
}

test("in a message, each note in the viewer shows its own words", async ({ page }) => {
  const room = await newChannel("notes");
  await share(room, "two of them", [
    ["one.txt", Buffer.from("Bring chairs")],
    ["two.txt", Buffer.from("Bring tea")],
  ]);
  await visit(page, room);
  await page.getByRole("button", { name: "one.txt" }).click();
  await expect(viewer(page).getByText("Bring chairs")).toBeVisible();
  await page.keyboard.press("ArrowRight");
  await expect(viewer(page).getByText("Bring tea")).toBeVisible();
});

test("in a message, the arrows pass over what is still covered", async ({ page }) => {
  const room = await newChannel("together");
  const { attachmentIds } = await share(room, "three of them", [
    ["left.png", png([150, 40, 40])],
    ["middle.png", png([40, 150, 40])],
    ["right.png", png([40, 40, 150])],
  ]);
  await send("put", `/api/attachments/${attachmentIds[1]}/sensitive`, { sensitive: true });
  await visit(page, room);
  await page.getByRole("button", { name: "left.png" }).click();
  const title = viewer(page).locator("header").first();
  await expect(title).toContainText("1 of 2");
  await page.keyboard.press("ArrowRight");
  await expect(title).toContainText("right.png");
  await page.keyboard.press("ArrowRight");
  await expect(title).toContainText("left.png");
  await page.keyboard.press("Escape");

  // Shown by choice, it takes its place among them.
  await page.getByRole("button", { name: /Marked sensitive/ }).click();
  await page.getByRole("button", { name: "left.png" }).click();
  await expect(title).toContainText("1 of 3");
  await page.keyboard.press("ArrowRight");
  await expect(title).toContainText("middle.png");
});

const question = (page: Page, name = "Delete this photo?") => page.getByRole("dialog", { name });
const confirm = (page: Page, name?: string) =>
  question(page, name).getByRole("button", { name: "Delete" }).click();
/** What is said where a file was, in the messages themselves. */
const removed = (page: Page, what = "Photo removed") =>
  page.locator("[data-file-removed]").filter({ hasText: what });
const remove = (id: string) => send("delete", `/api/attachments/${id}`);

/** A photo nobody has sent before, on this run or another. */
const fresh = () =>
  png([randomInt(256), randomInt(256), randomInt(256)], 200 + randomInt(200), 200 + randomInt(200));

test("a file deleted from the list leaves its message saying what it was", async ({ page }) => {
  const room = await newChannel("deleting");
  await share(room, "look at this", [["photo.png", fresh()]]);
  await share(room, "", [["alone.pdf", pdf()]]);
  await openPanel(page, room);

  await choose(page, "photo.png", "Delete photo");
  await expect(question(page)).toHaveAccessibleDescription(
    /photo\.png.*This frees \d+(\.\d+)? K?B\. The message stays\./,
  );
  await expect(question(page)).not.toContainText("Other barazas");
  // Enter, pressed without reading, deletes nothing.
  await expect(question(page).getByRole("button", { name: "Cancel" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(question(page)).toHaveCount(0);
  await expect(panel(page).getByRole("button", { name: "Options for photo.png" })).toBeFocused();
  await expect(file(page, "photo.png")).toBeVisible();

  await choose(page, "photo.png", "Delete photo");
  await confirm(page);
  await expect(file(page, "photo.png")).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  await expect(removed(page)).toBeVisible();
  await expect(page.getByText("look at this", { exact: true })).toBeVisible();

  // With no words and nothing else on it, the message keeps its place too.
  await choose(page, "alone.pdf", "Delete document");
  await confirm(page, "Delete this document?");
  await expect(removed(page, "Document removed")).toBeVisible();
  await expect(panel(page).getByText("Nothing shared here yet")).toHaveCount(2);

  await page.reload();
  await expect(removed(page)).toBeVisible();
  await expect(removed(page, "Document removed")).toBeVisible();
});

test("a file never copied here frees nothing by going", async ({ page }) => {
  const room = await newChannel("elsewhere");
  const { attachmentIds } = await share(room, "from afar", [["far.png", fresh()]]);
  // As the server describes one from another baraza that nobody here opened.
  await page.route(`**/api/rooms/${room.id}/files/${attachmentIds[0]}`, async (route) => {
    const answer = await route.fetch();
    await route.fulfill({
      response: answer,
      json: { ...(await answer.json()), origin: "elsewhere.example.org", held: false },
    });
  });
  await openPanel(page, room);
  await choose(page, "far.png", "Delete photo");
  await expect(question(page)).toHaveAccessibleDescription(/The message stays\./);
  await expect(question(page)).not.toContainText("This frees");
});

test("a file deleted from the viewer closes it", async ({ page }) => {
  const room = await newChannel("viewing");
  await share(room, "one", [["one.png", fresh()]]);
  await openPanel(page, room);
  await file(page, "one.png").click();
  await viewer(page).getByRole("button", { name: "Options for one.png" }).click();
  await page.getByRole("menuitem", { name: "Delete photo" }).click();
  // Escape answers the question, and leaves the photo open behind it.
  await expect(question(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(question(page)).toHaveCount(0);
  await expect(viewer(page).getByRole("img", { name: "one.png" })).toBeVisible();

  await viewer(page).getByRole("button", { name: "Options for one.png" }).click();
  await page.getByRole("menuitem", { name: "Delete photo" }).click();
  await confirm(page);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  await expect(removed(page)).toBeVisible();
});

test("a file somebody else deletes goes from an open page, and nothing typed does", async ({
  page,
}) => {
  const room = await newChannel("hearing");
  const { attachmentIds } = await share(room, "three", [
    ["one.png", fresh()],
    ["two.png", fresh()],
    ["three.png", fresh()],
  ]);
  await openPanel(page, room);
  const draft = page.getByRole("textbox", { name: /message/i });
  await draft.fill("half a thought");

  // The one being looked at, the one being asked about, and one in a message.
  await file(page, "one.png").click();
  await expect(viewer(page).getByRole("img", { name: "one.png" })).toBeVisible();
  await remove(attachmentIds[0]!);
  await expect(viewer(page)).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  await expect(file(page, "one.png")).toHaveCount(0);
  await expect(removed(page)).toHaveCount(1);

  await choose(page, "two.png", "Delete photo");
  await expect(question(page)).toBeVisible();
  await remove(attachmentIds[1]!);
  await expect(question(page)).toHaveCount(0);
  await expect(panel(page)).toBeFocused();
  await expect(removed(page)).toHaveCount(2);

  const photo = page.locator("[data-message-id]").getByRole("button", { name: "three.png" });
  await photo.focus();
  await remove(attachmentIds[2]!);
  await expect(removed(page)).toHaveCount(3);
  await expect(removed(page).first()).toBeFocused();
  await expect(draft).toHaveValue("half a thought");
});

test("what cannot be deleted says why, and stays", async ({ page }) => {
  const room = await newChannel("refusing");
  await share(room, "one", [["one.png", fresh()]]);
  await openPanel(page, room);
  await choose(page, "one.png", "Delete photo");
  const why = question(page).getByRole("alert");
  for (const [status, code, said] of [
    [500, undefined, "We couldn't delete this file. Check your connection and try again."],
    [403, undefined, "You are not allowed to delete this file."],
    [409, "file_scheduled", /waiting to be sent\. Change that message/],
    [409, "file_is_cover", /cover of an event\. Change the cover in the event/],
  ] as const) {
    await page.route("**/api/attachments/*", (route) =>
      route.fulfill({ status, json: { message: "relation is locked", code } }),
    );
    await confirm(page);
    await expect(why).toHaveText(said);
    await page.unroute("**/api/attachments/*");
  }
  expect(await violations(page)).toEqual([]);
  await expect(file(page, "one.png")).toBeVisible();

  // And it is tried again from there.
  await confirm(page);
  await expect(removed(page)).toBeVisible();
});

test("the question says what deleting will not do", async ({ page }) => {
  const room = await newChannel("caveats");
  const twice = fresh();
  await share(room, "one", [["one.png", twice]]);
  await share(room, "again", [["again.png", twice]]);
  await share(room, "theirs", [["theirs.png", fresh()]], { headers: somebodyElse });
  await page.route(`**/api/rooms/${room.id}/files?*`, async (route) => {
    const response = await route.fetch();
    const listed = await response.json();
    for (const one of listed.files) if (one.filename === "theirs.png") one.mayDelete = false;
    await route.fulfill({ response, json: listed });
  });
  // As the server says of a channel that other servers take part in.
  await page.route(/\/api\/rooms(\/[^/]+)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const response = await route.fetch();
    const answer = await response.json();
    for (const one of Array.isArray(answer) ? answer : [answer]) one.federated = true;
    await route.fulfill({ response, json: answer });
  });
  await openPanel(page, room);
  await choose(page, "one.png", "Delete photo");
  await expect(question(page)).toContainText(
    "You sent this file more than once, so no space is freed until the other copies go.",
  );
  await expect(question(page)).toContainText("Other barazas may keep their copy.");
  await page.keyboard.press("Escape");

  // Not offered where the server would refuse it.
  await panel(page).getByRole("button", { name: "Options for theirs.png" }).click();
  await expect(page.getByRole("menuitem", { name: "Download" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: /Delete/ })).toHaveCount(0);
});

for (const [size, viewport] of [
  ["a phone", { width: 390, height: 844 }],
  ["a desktop", { width: 1280, height: 800 }],
] as const) {
  test(`deleting a file has no accessibility violations on ${size}`, async ({ page }) => {
    test.setTimeout(90_000);
    await page.setViewportSize(viewport);
    const room = await newChannel("audited");
    await share(room, "one", [["one.png", fresh()]]);
    await openPanel(page, room);
    await choose(page, "one.png", "Delete photo");
    await expect(question(page)).toContainText("This frees");
    expect(await violations(page), "asking").toEqual([]);
    await confirm(page);
    await expect(file(page, "one.png")).toHaveCount(0);
    await panel(page).getByRole("button", { name: "Close media and files" }).click();
    await expect(removed(page)).toBeVisible();
    expect(await violations(page), "deleted").toEqual([]);
  });
}

test.describe("with a finger", () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  test("both answers are large enough to press", async ({ page, browserName }) => {
    test.skip(browserName === "firefox", "has no emulation of a phone");
    const room = await newChannel("finger");
    await share(room, "one", [["one.png", fresh()]]);
    await openPanel(page, room);
    await choose(page, "one.png", "Delete photo");
    for (const name of ["Cancel", "Delete"]) {
      const answer = question(page).getByRole("button", { name });
      // Not the box it is drawn in, which grows as the question appears.
      const size = await answer.evaluate(
        ({ offsetWidth: across, offsetHeight: down }: HTMLElement) => Math.min(across, down),
      );
      expect(size, name).toBeGreaterThanOrEqual(44);
    }
  });
});
