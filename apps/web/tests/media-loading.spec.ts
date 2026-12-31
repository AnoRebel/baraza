import { createServer, request as httpRequest } from "node:http";
import { type AddressInfo, connect, createServer as createTcpServer, type Socket } from "node:net";

import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { violations } from "./axe.helpers";
import { gif, png, wav, webm } from "./media.helpers";
import { becomes, founderAgain, PASSWORD, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * Choosing whether photos and media download by themselves.
 *
 * What is checked is what the page asks the server for, since that is what
 * somebody pays for. The service worker is left out: it would answer some of
 * those requests from its own store.
 */
test.use({ serviceWorkers: "block" });

const run = Date.now().toString(36);
const link = "https://pages.example/meetup";
const card = "https://pages.example/card.png";

let outside: APIRequestContext;
let founder: Record<string, string>;

interface Channel {
  id: string;
  /** Attachment IDs, by filename. */
  files: Record<string, string>;
}
let channel: Channel;
let another: Channel;

async function send(method: "post" | "put", path: string, data?: unknown) {
  const response = await outside[method](path, { headers: founder, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  return (await response.text()) ? response.json() : undefined;
}

/** Shares a message, with a file if one is given, and answers its ID. */
async function share(room: Channel, body: string, name?: string, buffer?: Buffer, root?: string) {
  const attachmentIds: string[] = [];
  if (name && buffer) {
    const uploaded = await outside.post(`/api/rooms/${room.id}/attachments`, {
      headers: founder,
      multipart: { file: { name, mimeType: "application/octet-stream", buffer } },
    });
    expect(uploaded.ok(), `${name} was refused: ${await uploaded.text()}`).toBeTruthy();
    room.files[name] = (await uploaded.json()).id;
    attachmentIds.push(room.files[name]!);
  }
  const path = root ? `threads/${encodeURIComponent(root)}/replies` : "messages";
  const sent = await send("post", `/api/rooms/${room.id}/${path}`, { body, attachmentIds });
  return sent.id as string;
}

async function newChannel(name: string): Promise<Channel> {
  const slug = `${name}-${test.info().project.name}-${Date.now().toString(36)}`;
  const { id } = await send("post", "/api/rooms", { slug, name: slug, topic: "Things to see" });
  return { id, files: {} };
}

/** One of everything that is drawn from something downloaded. */
async function withEverything(name: string) {
  const room = await newChannel(name);
  await share(room, `${run} the link ${link}`);
  await share(room, `${run} the photo`, "photo.png", png([200, 60, 40], 640, 480));
  await share(room, `${run} the dance`, "dance.gif", gif());
  await share(room, `${run} the clip`, "clip.webm", webm());
  await share(room, `${run} the song`, "song.wav", wav());
  return room;
}

test.beforeAll(async ({ baseURL }, testInfo) => {
  testInfo.setTimeout(120_000);
  outside = await playwrightRequest.newContext({ baseURL: baseURL! });
  founder = asFounder();
  channel = await withEverything("media");
  another = await withEverything("elsewhere");
});

test.afterAll(() => outside?.dispose());

type Choice = "always" | "not-mobile" | "never";

/**
 * A page with this choice made, and what it asks for from then on.
 *
 * Link previews are off on a server nobody has set up for them, so here the
 * server says that it has them and the page linked to is made up.
 */
async function prepare(page: Page, choice?: Choice, offered: string[] = []): Promise<string[]> {
  if (choice) {
    await page.addInitScript((value) => {
      if (!sessionStorage.getItem("chosen")) {
        localStorage.setItem("baraza.media.loading", value);
        localStorage.removeItem("baraza.media.loading.rooms");
        sessionStorage.setItem("chosen", "yes");
      }
    }, choice);
  }
  await page.route("**/api/server", async (route) => {
    const response = await route.fetch();
    const server = await response.json();
    await route.fulfill({
      response,
      json: { ...server, capabilities: [...server.capabilities, "link-previews", ...offered] },
    });
  });
  await page.route("**/api/previews", (route) =>
    route.fulfill({ json: { url: link, title: "The December meetup", imageUrl: card } }),
  );
  await page.route(card, (route) =>
    route.fulfill({ contentType: "image/png", body: png([40, 90, 200], 64, 64) }),
  );

  const asked: string[] = [];
  page.on("request", (request) => {
    const { pathname } = new URL(request.url());
    if (/^\/api\/attachments\/[0-9a-f]{8}-/.test(pathname)) asked.push(pathname);
    if (pathname === "/api/previews" || request.url() === card) asked.push(pathname);
  });
  return asked;
}

async function visit(page: Page, room: Channel) {
  await page.goto(`/rooms/${room.id}`);
  await page.getByRole("textbox", { name: /message/i }).waitFor();
}

/** Long enough for anything that was going to be asked for. */
const settle = (page: Page) => page.waitForTimeout(1000);

const messages = (page: Page) => page.locator("section").filter({ has: page.locator("header") });
const viewer = (page: Page) => page.getByRole("dialog");
const panel = (page: Page) => page.getByRole("complementary", { name: "Media and files" });
/** What stands in for something not downloaded, where messages are drawn. */
const placeholder = (page: Page, name: string) =>
  messages(page).getByRole("button", {
    name: new RegExp(`${name}.*${name === "pages.example" ? "Show preview" : "Download"}`),
  });
const everything = ["photo.png", "dance.gif", "clip.webm", "song.wav", "pages.example"];

async function chooseHere(page: Page, choice: string) {
  await page.locator("[data-conversation-menu]").click();
  await page.getByRole("menuitemradio", { name: choice }).click();
}

test("with Never, nothing is requested until it is asked for", async ({ page }) => {
  const asked = await prepare(page, "never");
  await visit(page, channel);
  for (const name of everything) await expect(placeholder(page, name)).toBeVisible();
  await expect(placeholder(page, "photo.png")).toContainText(/\d+(\.\d+)? (B|KB)/);

  await page.getByRole("button", { name: "Media and files", exact: true }).click();
  for (const name of ["photo.png", "dance.gif", "clip.webm"]) {
    await expect(
      panel(page).getByRole("button", { name: new RegExp(`${name}.*Download`) }),
    ).toBeVisible();
  }
  await expect(panel(page).getByRole("button", { name: /^song.wav/ })).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);
  await panel(page).getByRole("button", { name: "Close media and files" }).click();
  // The messages move over once it has gone.
  await expect(panel(page)).toHaveCount(0);
  // A link's summary is not a file to keep.
  await expect(messages(page).getByRole("button", { name: /pages.example/ })).not.toContainText(
    "Download",
  );

  await placeholder(page, "photo.png").click();
  await expect(messages(page).getByRole("img", { name: "photo.png" })).toBeVisible();
  await settle(page);
  expect(asked).toEqual([`/api/attachments/${channel.files["photo.png"]}/preview`]);
});

test("a conversation set to Always loads everything, and others still nothing", async ({
  page,
}) => {
  const asked = await prepare(page, "never");
  const toldFrom: (string | undefined)[] = [];
  page.on("request", (request) => {
    if (request.url() === card) toldFrom.push(request.headers().referer);
  });
  await visit(page, channel);
  await expect(placeholder(page, "photo.png")).toBeVisible();
  await chooseHere(page, "Always");

  await expect(messages(page).getByRole("img", { name: "photo.png" })).toBeVisible();
  await expect(messages(page).getByRole("button", { name: /Download|Show preview/ })).toHaveCount(
    0,
  );
  await expect(page.getByRole("link", { name: /The December meetup/ })).toBeVisible();
  await expect
    .poll(() => new Set(asked).size, { message: "four files, the card and its picture" })
    .toBe(6);
  await settle(page);
  // Once, and the site it is on is not told where it was linked.
  expect(toldFrom).toEqual([undefined]);

  // Without loading the page again, which would forget what it was allowed.
  asked.length = 0;
  await page.locator(`a[href*="${another.id}"]`).first().click();
  await expect(placeholder(page, "photo.png")).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);

  // Back to the setting, which the menu says.
  await visit(page, channel);
  await page.locator("[data-conversation-menu]").click();
  const own = (name: string) => page.getByRole("menuitemradio", { name });
  await expect(own("Always")).toBeChecked();
  await own("Use my setting").click();
  await page.reload();
  await expect(placeholder(page, "photo.png")).toBeVisible();
});

test("each one asked for takes its place, and the keyboard with it", async ({ page }) => {
  const asked = await prepare(page, "never");
  await visit(page, channel);
  const focused = page.locator(":focus");

  for (const [name, now] of [
    ["photo.png", () => messages(page).getByRole("img", { name: "photo.png" })],
    ["dance.gif", () => messages(page).getByRole("img", { name: "dance.gif" })],
    ["clip.webm", () => messages(page).locator("video")],
    ["song.wav", () => messages(page).getByRole("slider", { name: "Seek" }).last()],
    ["pages.example", () => page.getByRole("link", { name: /The December meetup/ })],
  ] as const) {
    asked.length = 0;
    await placeholder(page, name).focus();
    await page.keyboard.press("Enter");
    await expect(now()).toBeVisible();
    await expect(placeholder(page, name)).toHaveCount(0);
    await settle(page);
    expect(await focused.count(), `the keyboard was lost after ${name}`).toBe(1);
    const theirs = name in channel.files ? channel.files[name]! : /previews|card/;
    for (const path of asked) expect(path).toMatch(theirs);
    expect(asked, name).not.toEqual([]);
  }
});

test("the viewer's arrows do not download what they reach", async ({ page }) => {
  const asked = await prepare(page, "never");
  await visit(page, channel);
  await page.getByRole("button", { name: "Media and files", exact: true }).click();
  const tile = panel(page).getByRole("button", { name: /^photo.png/ });
  await tile.click();
  await expect(tile.getByRole("img", { includeHidden: true })).toBeVisible();
  await expect(tile).toBeFocused();
  // A second press opens it, which is asking for the whole of it.
  await tile.click();
  await expect(viewer(page).getByRole("img", { name: "photo.png" })).toBeVisible();
  await settle(page);

  asked.length = 0;
  await page.keyboard.press("ArrowLeft");
  const waiting = viewer(page).getByRole("button", { name: /dance.gif.*Download/ });
  await expect(waiting).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);

  await waiting.focus();
  await page.keyboard.press("Enter");
  await expect(viewer(page).getByRole("img", { name: "dance.gif" })).toBeVisible();
  await expect(viewer(page)).toBeFocused();
  for (const path of asked) expect(path).toContain(channel.files["dance.gif"]);

  // Text is read by the page itself, and is no different.
  await page.keyboard.press("ArrowRight");
  await expect(viewer(page).getByRole("img", { name: "photo.png" })).toBeVisible();
});

test("a thread, and a note reached in the viewer, wait as well", async ({ page }) => {
  const room = await newChannel("threads");
  const root = await share(room, "the venue", "venue.png", png([40, 90, 200]));
  await share(room, "inside", "inside.png", png([90, 40, 200]), root);
  await share(room, "notes", "notes.txt", Buffer.from("Bring chairs"));
  await share(room, "the plan", "plan.png", png([10, 90, 20]));
  const asked = await prepare(page, "never");
  await visit(page, room);
  await page.getByRole("button", { name: /1 reply/ }).click();
  const thread = page.getByRole("complementary", { name: "Thread" });
  for (const name of ["venue.png", "inside.png"]) {
    await expect(
      thread.getByRole("button", { name: new RegExp(`${name}.*Download`) }),
    ).toBeVisible();
  }
  await settle(page);
  expect(asked).toEqual([]);

  await page.getByRole("button", { name: "Media and files", exact: true }).click();
  await panel(page)
    .getByRole("button", { name: /^plan.png/ })
    .click();
  await panel(page)
    .getByRole("button", { name: /^plan.png/ })
    .click();
  await expect(viewer(page).getByRole("img", { name: "plan.png" })).toBeVisible();
  asked.length = 0;
  await page.keyboard.press("ArrowRight");
  await expect(viewer(page).getByRole("button", { name: /notes.txt.*Download/ })).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);
  await viewer(page)
    .getByRole("button", { name: /notes.txt.*Download/ })
    .click();
  await expect(viewer(page).getByText("Bring chairs")).toBeVisible();
});

test("a sensitive photo stays covered, and uncovering it asks for it", async ({ page }) => {
  const room = await newChannel("careful");
  await share(room, "careful", "careful.png", png([120, 20, 20], 640, 480));
  await send("put", `/api/attachments/${room.files["careful.png"]}/sensitive`, { sensitive: true });
  const asked = await prepare(page, "never");
  await visit(page, room);
  const cover = messages(page).getByRole("button", { name: /Marked sensitive/ });
  await expect(cover).toBeVisible();
  const { width, height } = (await cover.boundingBox())!;
  expect(Math.min(width, height), "no room for the cover's words").toBeGreaterThan(80);
  await page.getByRole("button", { name: "Media and files", exact: true }).click();
  await expect(panel(page).getByRole("button", { name: /Marked sensitive/ })).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);

  await cover.click();
  await expect(messages(page).getByRole("img", { name: "careful.png" })).toBeVisible();
  expect(new Set(asked)).toEqual(
    new Set([`/api/attachments/${room.files["careful.png"]}/preview`]),
  );
});

test("a file sent from here was asked for by sending it", async ({ page }) => {
  const room = await newChannel("sending");
  await prepare(page, "never");
  await visit(page, room);
  await page
    .locator('input[type="file"]')
    .first()
    .setInputFiles({ name: "mine.png", mimeType: "image/png", buffer: png([20, 90, 90]) });
  const ready = page.getByRole("button", { name: "Send", exact: true });
  await expect(ready).toBeEnabled();
  await ready.click();
  await expect(messages(page).getByRole("img", { name: "mine.png" })).toBeVisible();
  await share(room, "theirs", "theirs.png", png([90, 20, 90]));
  await expect(placeholder(page, "theirs.png")).toBeVisible();
});

test("a file sent through the server after all was asked for by sending it", async ({ page }) => {
  const room = await newChannel("directly");
  await prepare(page, "never", ["direct-transfers"]);
  await page.route(`**/api/rooms/${room.id}/members`, (route) =>
    route.fulfill({ json: [{ id: "somebody-else", username: "amina", address: "@amina" }] }),
  );
  await page.route(`**/api/rooms/${room.id}/transfers`, (route) =>
    route.fulfill({ status: 503, json: { error: { code: "unavailable", message: "Not now" } } }),
  );
  await visit(page, room);
  const instead = page.getByRole("button", { name: "Send through the server instead" });
  await expect(async () => {
    if (await instead.count()) return;
    await page.evaluate(
      ({ roomId, bytes }) => {
        const file = new File([new Uint8Array(bytes)], "mine.png", { type: "image/png" });
        window.dispatchEvent(
          new CustomEvent("baraza:offer-transfer", { detail: { roomId, file } }),
        );
      },
      { roomId: room.id, bytes: [...png([20, 90, 90])] },
    );
    await expect(instead).toBeVisible({ timeout: 2000 });
  }).toPass();
  await instead.first().click();
  await expect(messages(page).getByRole("img", { name: "mine.png" })).toBeVisible();
  await expect(placeholder(page, "mine.png")).toHaveCount(0);
});

test("leaving Wi-Fi takes nothing away, and stops what comes next", async ({ page }) => {
  await page.addInitScript(() => {
    const connection = Object.assign(new EventTarget(), { type: "wifi", saveData: false });
    Object.defineProperty(navigator, "connection", { value: connection });
    Object.assign(window, {
      goMobile: () => {
        connection.type = "cellular";
        connection.dispatchEvent(new Event("change"));
      },
    });
  });
  const room = await newChannel("moving");
  await share(room, "before", "before.png", png([20, 90, 20]));
  await share(room, "a song", "song.wav", wav());
  await share(room, "a clip", "clip.webm", webm());
  await share(room, `see ${link}`);
  const asked = await prepare(page);
  await visit(page, room);
  const before = messages(page).getByRole("img", { name: "before.png" });
  await expect(before).toBeVisible();
  await expect.poll(() => asked.length).toBeGreaterThan(3);
  await settle(page);

  asked.length = 0;
  await page.evaluate(() => (window as unknown as { goMobile: () => void }).goMobile());
  await share(room, "after", "after.png", png([20, 20, 90]));
  await expect(placeholder(page, "after.png")).toBeVisible();
  await expect(before).toBeVisible();
  await expect(messages(page).locator("video")).toBeVisible();
  await expect(messages(page).locator("audio")).toHaveCount(1);
  await expect(page.getByRole("link", { name: /The December meetup/ })).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);
});

test("a photo still on another baraza has the same placeholder, and opens", async ({ page }) => {
  const elsewhere = (value: unknown): unknown => {
    if (Array.isArray(value)) return value.map(elsewhere);
    if (!value || typeof value !== "object") return value;
    const { previewUrl, ...rest } = value as Record<string, unknown>;
    const copy = Object.fromEntries(Object.entries(rest).map(([k, v]) => [k, elsewhere(v)]));
    return previewUrl ? { ...copy, held: false, origin: "arusha.example" } : copy;
  };
  const room = await newChannel("faraway");
  await share(room, "from Arusha", "faraway.png", png([20, 120, 120]));
  const asked = await prepare(page, "always");
  let copied = false;
  await page.route(/\/api\/rooms\/[^/]+\/(messages|files)/, async (route) => {
    const response = await route.fetch();
    if (copied) return route.fulfill({ response });
    await route.fulfill({ response, json: elsewhere(await response.json()) });
  });
  await visit(page, room);
  await expect(placeholder(page, "faraway.png")).toBeVisible();
  await page.getByRole("button", { name: "Media and files", exact: true }).click();
  const tile = panel(page).getByRole("button", { name: /faraway.png.*Download/ });
  await expect(tile).toBeVisible();
  await settle(page);
  expect(asked).toEqual([]);
  await panel(page).getByRole("button", { name: "Close media and files" }).click();
  // The photo moves over once the panel has faded, from under a press on it.
  await expect(panel(page)).toHaveCount(0);

  // Opening it copies it here, and the message says so without being read again.
  copied = true;
  await placeholder(page, "faraway.png").click();
  await expect(viewer(page).getByRole("img", { name: "faraway.png" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(messages(page).getByRole("img", { name: "faraway.png" })).toBeVisible();
  await expect(placeholder(page, "faraway.png")).toHaveCount(0);
});

test("a link with nothing to show says so once asked", async ({ page }) => {
  await prepare(page, "never");
  await page.route("**/api/previews", (route) => route.fulfill({ status: 204 }));
  await visit(page, channel);
  await placeholder(page, "pages.example").focus();
  await page.keyboard.press("Enter");
  await expect(messages(page).getByText("Nothing to show.")).toBeFocused();
});

test("a link that could not be looked up can be tried again", async ({ page }) => {
  await prepare(page, "never");
  let reachable = false;
  await page.route("**/api/previews", (route) =>
    reachable
      ? route.fulfill({ json: { url: link, title: "The December meetup" } })
      : route.abort("connectionfailed"),
  );
  await visit(page, channel);
  await placeholder(page, "pages.example").focus();
  await page.keyboard.press("Enter");
  await expect(messages(page).getByText("We couldn't get this preview.")).toBeVisible();
  await expect(messages(page).getByText("Nothing to show.")).toHaveCount(0);
  await expect(placeholder(page, "pages.example")).toBeFocused();

  reachable = true;
  await page.keyboard.press("Enter");
  await expect(page.getByRole("link", { name: /The December meetup/ })).toBeFocused();
});

for (const [size, viewport] of [
  ["a phone", { width: 390, height: 844 }],
  ["a desktop", { width: 1280, height: 800 }],
] as const) {
  test(`choosing works by keyboard, and can be read and pressed on ${size}`, async ({ page }) => {
    test.setTimeout(120_000);
    await page.setViewportSize(viewport);
    await prepare(page, "not-mobile");
    await page.goto("/settings?tab=appearance");
    const setting = page.getByRole("radiogroup", {
      name: "Download photos and media automatically",
    });
    const option = (name: string) => setting.getByRole("radio", { name, exact: true });
    await expect(option("Not on mobile data")).toBeChecked();
    await expect(page.getByText("This device can't tell when it is on mobile data.")).toBeVisible();
    await option("Not on mobile data").focus();
    await page.keyboard.press("ArrowDown");
    await expect(option("Never")).toBeChecked();
    expect(await violations(page), "the setting").toEqual([]);
    const rows = await setting
      .locator("label")
      .evaluateAll((all) => all.map((one) => one.getBoundingClientRect().height));
    expect(Math.min(...rows)).toBeGreaterThanOrEqual(44);

    await visit(page, channel);
    await expect(placeholder(page, "photo.png")).toBeVisible();
    expect(await violations(page), "the placeholders").toEqual([]);
    for (const box of await messages(page)
      .getByRole("button", { name: /Download|Show preview/ })
      .all()) {
      const { x, width, height } = (await box.boundingBox())!;
      expect(Math.min(width, height)).toBeGreaterThanOrEqual(44);
      expect(x, "cut off at the side").toBeGreaterThanOrEqual(0);
    }

    await page.locator("[data-conversation-menu]").click();
    await expect(
      page.getByRole("menuitemradio", {
        name: "Download photos and media automatically: Use my setting",
      }),
    ).toBeChecked();
    expect(await violations(page), "the menu").toEqual([]);

    // The players too, once they are there.
    await page.keyboard.press("Escape");
    await chooseHere(page, "Always");
    const conversation = (await messages(page).boundingBox())!;
    for (const kind of ["video", "audio"]) {
      // The whole of what is drawn for it, in the box its message gives it.
      const player = messages(page).locator(`div.flex-wrap > div:has(${kind}) > :first-child`);
      await expect(player).toBeVisible();
      const { x, width } = (await player.boundingBox())!;
      expect(x, `the ${kind} is cut off at the left`).toBeGreaterThanOrEqual(conversation.x);
      expect(x + width, `the ${kind} is cut off at the right`).toBeLessThanOrEqual(
        conversation.x + conversation.width,
      );
    }
  });
}

test.describe("with what is kept to read offline", () => {
  test.use({ serviceWorkers: "allow" });

  const kept = (page: Page) => page.evaluate(() => caches.keys());

  /** Under the control of the service worker, as every visit but the first is. */
  async function controlled(page: Page) {
    // Drawn each time before it is left: a page left while it is still loading
    // what it is made of loads itself again, which calls off where it was going.
    const drawn = () => page.locator("nav").first().waitFor();
    await drawn();
    await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
    await page.reload();
    await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
    await drawn();
  }

  const length = async (path: string) =>
    (await (await outside.get(path, { headers: founder })).body()).length;

  /** A channel with one photo in it, and how much its clear preview and its cover weigh. */
  async function withPhoto(name: string) {
    const room = await newChannel(name);
    await share(room, "careful", "careful.png", png([120, 20, 20], 640, 480));
    const path = `/api/attachments/${room.files["careful.png"]}`;
    const mark = (sensitive: boolean) => send("put", `${path}/sensitive`, { sensitive });
    await mark(true);
    const sizes = {
      cover: await length(`${path}/preview`),
      clear: await length(`${path}/preview?reveal=1`),
    };
    await mark(false);
    return { room, path, mark, ...sizes };
  }

  /** How much of a picture is drawn, going by what its address gives this page. */
  const drawn = (picture: Locator) =>
    expect(picture)
      .toHaveJSProperty("complete", true)
      .then(() =>
        picture.evaluate(async (image: HTMLImageElement) =>
          image.naturalWidth
            ? (await (await fetch(image.currentSrc)).arrayBuffer()).byteLength
            : "nothing",
        ),
      );
  const photo = (page: Page) => messages(page).getByRole("img", { name: "careful.png" });
  const covering = (page: Page) => messages(page).getByRole("button", { name: /Marked sensitive/ });

  test("a photo marked since its message was read arrives covered", async ({ page }) => {
    // As for a page that was away when the server said so.
    await page.routeWebSocket(/\/api\/live/, (socket) => {
      socket.connectToServer().onMessage((frame) => {
        if (!String(frame).includes('"file.marked"')) socket.send(frame);
      });
    });
    const { room, path, mark, cover, clear } = await withPhoto("since");
    await prepare(page, "never");
    await visit(page, room);
    await controlled(page);
    await expect(placeholder(page, "careful.png")).toBeVisible();

    await mark(true);
    await placeholder(page, "careful.png").click();
    expect(await drawn(photo(page))).toBe(cover);

    // And that answer does not outlive the mark.
    await mark(false);
    await chooseHere(page, "Always");
    await page.reload();
    expect(await drawn(photo(page))).toBe(clear);

    // Nor is the photo kept as a cover, for a page that still thinks it marked.
    const covered = `${path}/preview?cover=1`;
    const weighs = (url: string) =>
      fetch(url).then(async (response) => (await response.arrayBuffer()).byteLength);
    expect(await page.evaluate(weighs, covered)).toBe(clear);
    await mark(true);
    expect(await page.evaluate(weighs, covered)).toBe(cover);
  });

  test("a photo kept before it was marked is not its own cover", async ({ page }) => {
    const { room, mark, cover, clear } = await withPhoto("before");
    await prepare(page, "always");
    await visit(page, room);
    await controlled(page);
    expect(await drawn(photo(page))).toBe(clear);

    await mark(true);
    await page.reload();
    const picture = covering(page).locator("img");
    await expect(picture).toBeVisible();
    expect(await drawn(picture)).toBe(cover);
    await covering(page).click();
    expect(await drawn(photo(page))).toBe(clear);

    await mark(false);
    await page.reload();
    expect(await drawn(photo(page))).toBe(clear);
  });

  for (const order of [
    ["cover", "clear"],
    ["clear", "cover"],
  ] as const) {
    test(`the ${order[0]} of a sensitive photo is not taken for the ${order[1]}`, async ({
      page,
    }) => {
      const room = await newChannel("covered");
      await share(room, "careful", "careful.png", png([120, 20, 20], 640, 480));
      const path = `/api/attachments/${room.files["careful.png"]}/preview`;
      await send("put", path.replace("preview", "sensitive"), { sensitive: true });
      const address = { cover: `${path}?cover=1`, clear: `${path}?reveal=1` };
      const sent = {
        cover: (await (await outside.get(address.cover, { headers: founder })).body()).length,
        clear: (await (await outside.get(address.clear, { headers: founder })).body()).length,
      };
      expect(sent.cover).not.toBe(sent.clear);

      await page.goto("/");
      await controlled(page);
      const read = (url: string) =>
        page.evaluate(async (from) => (await (await fetch(from)).arrayBuffer()).byteLength, url);
      for (const which of order) expect(await read(address[which]), which).toBe(sent[which]);
      // Asked for by somebody who does not know of the mark, and kept for nobody.
      expect(await read(path)).toBe(sent.cover);
      const plain = await page.evaluate(async (from) => Boolean(await caches.match(from)), path);
      expect(plain, "an answer about a mark outlives it").toBe(false);
      // And again, now that both are kept.
      await page.context().setOffline(true);
      for (const which of order) expect(await read(address[which]), which).toBe(sent[which]);
      // Anything else added to an address still names the same picture.
      expect(await read(`${address.clear}&size=2`)).toBe(sent.clear);
      expect(await read(`${address.cover}&size=2`)).toBe(sent.cover);
      await page.context().setOffline(false);
    });
  }

  test("what was kept goes with an older version, and with signing out", async ({
    page,
    baseURL,
  }) => {
    await becomes(page.context(), baseURL!, await founderAgain(baseURL!));
    await page.addInitScript(() => {
      if (sessionStorage.getItem("planted")) return;
      sessionStorage.setItem("planted", "yes");
      void caches.open("baraza-attachments").then((old) => old.put("/x", new Response("mixed")));
    });
    await page.goto("/");
    await controlled(page);
    await expect.poll(() => kept(page)).not.toContain("baraza-attachments");

    await visit(page, channel);
    await page.evaluate(
      (url) =>
        fetch(url)
          .then((response) => response.arrayBuffer())
          .then(() => {}),
      `/api/attachments/${channel.files["photo.png"]}`,
    );
    const attachments = async () => (await kept(page)).filter((name) => /attachment/.test(name));
    await expect.poll(attachments).toHaveLength(1);

    await page.goto("/settings");
    await page.getByRole("button", { name: "Sign out", exact: true }).first().click();
    await page.waitForURL(/signin/);
    await expect.poll(attachments).toEqual([]);
  });

  /** Keeps a photo, as looking at it does, and says what is kept from then on. */
  async function keepOne(page: Page) {
    await controlled(page);
    await page.evaluate(
      (url) => fetch(url).then((response) => response.arrayBuffer().then(() => {})),
      `/api/attachments/${channel.files["photo.png"]}`,
    );
    const files = () =>
      page.evaluate(async () => {
        const names = (await caches.keys()).filter((name) => /attachment/.test(name));
        const all = await Promise.all(names.map(async (name) => (await caches.open(name)).keys()));
        return all.flat().map(({ url }) => new URL(url).pathname);
      });
    await expect.poll(files).toContain(`/api/attachments/${channel.files["photo.png"]}`);
    return files;
  }

  const neighbour = { username: "mwanaidi-makame", password: PASSWORD } as const;

  test("somebody else signing in does not find what was kept", async ({ page, baseURL }) => {
    // So that there is somebody of that name.
    await sessionOf(baseURL!, neighbour.username);
    await page.goto("/");
    const files = await keepOne(page);

    // Back to the sign-in page, after a session that ended while nobody looked.
    await page.context().clearCookies();
    await page.goto("/signin");
    await page.getByLabel("Username or email").fill(neighbour.username);
    await page.getByLabel("Password").fill(neighbour.password);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await page.waitForURL((url) => !url.pathname.startsWith("/signin"));
    expect(await files()).not.toContain(`/api/attachments/${channel.files["photo.png"]}`);
  });

  test("changing places without signing out leaves nothing either", async ({ page, baseURL }) => {
    await sessionOf(baseURL!, neighbour.username);
    await page.goto("/");
    const files = await keepOne(page);
    // The same person coming back keeps theirs.
    await page.reload();
    await page.locator("nav").first().waitFor();
    expect(await files()).toContain(`/api/attachments/${channel.files["photo.png"]}`);

    const changed = await page.evaluate(
      (body) =>
        fetch("/api/auth/signin", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }).then(({ status }) => status),
      neighbour,
    );
    expect(changed).toBe(200);
    await page.goto("/");
    await page.locator("nav").first().waitFor();
    expect(await files()).not.toContain(`/api/attachments/${channel.files["photo.png"]}`);
  });

  /**
   * The server at another address, which can be taken away.
   *
   * Rather than telling the browser that it is offline: Firefox, told so by a
   * check, opens no page at all, not even one it has kept.
   */
  async function within(baseURL: string) {
    const server = new URL(baseURL);
    const open = new Set<Socket>();
    const between = createTcpServer((near) => {
      const far = connect(Number(server.port), server.hostname);
      for (const [one, other] of [
        [near, far],
        [far, near],
      ] as const) {
        open.add(one);
        one.on("error", () => other.destroy());
        one.on("close", () => {
          open.delete(one);
          other.destroy();
        });
        one.pipe(other);
      }
    });
    await new Promise<void>((ready) => between.listen(0, server.hostname, ready));
    return {
      at: `http://${server.hostname}:${(between.address() as AddressInfo).port}`,
      leave() {
        between.close();
        for (const one of open) one.destroy();
      },
    };
  }

  test("a file that is deleted is not kept, on any page that hears of it", async ({
    page,
    baseURL,
  }) => {
    const { room, path } = await withPhoto("deleted");
    const { at, leave } = await within(baseURL!);
    await prepare(page, "always");
    await page.goto(`${at}/rooms/${room.id}`);
    await page.getByRole("textbox", { name: /message/i }).waitFor();
    let listening = 0;
    page.on("websocket", (socket) =>
      socket.on("framereceived", ({ payload }) => {
        if (String(payload).includes('"subscribed"')) listening += 1;
      }),
    );
    await controlled(page);
    await expect.poll(() => listening).toBeGreaterThan(0);
    await page.evaluate(
      (urls) => Promise.all(urls.map((url) => fetch(url).then((answer) => answer.blob()))),
      [path, `${path}/preview`, `${path}/preview?cover=1`, `${path}/preview?reveal=1`],
    );
    const files = () =>
      page.evaluate(async (path) => {
        const names = (await caches.keys()).filter((name) => /attachment/.test(name));
        const all = await Promise.all(names.map(async (name) => (await caches.open(name)).keys()));
        return all.flat().filter(({ url }) => url.includes(path)).length;
      }, path);
    await expect.poll(files).toBeGreaterThanOrEqual(3);

    const gone = await outside.delete(path, { headers: founder });
    expect(gone.ok()).toBeTruthy();
    await expect(messages(page).getByText("Photo removed")).toBeVisible();
    await expect.poll(files).toBe(0);
    // Nor drawn from what was last seen, with no connection to ask again.
    await page.unrouteAll();
    leave();
    await page.reload();
    await expect(messages(page).locator("[data-file-removed]")).toBeVisible();
    await expect(photo(page)).toHaveCount(0);
  });

  test("a file still on its way at sign-out is not kept", async ({ page, baseURL }) => {
    // In between, so that one answer can be held back from the worker too.
    const server = new URL(baseURL!);
    let release = () => {};
    let held = false;
    const between = createServer((incoming, outgoing) => {
      const onward = httpRequest(
        {
          host: server.hostname,
          port: server.port,
          path: incoming.url,
          method: incoming.method,
          headers: incoming.headers,
        },
        (answer) => {
          const pass = () => {
            outgoing.writeHead(answer.statusCode!, answer.headers);
            answer.pipe(outgoing);
          };
          if (!incoming.url!.endsWith("?late")) return pass();
          held = true;
          release = pass;
        },
      );
      onward.on("error", () => outgoing.destroy());
      incoming.pipe(onward);
    });
    await new Promise<void>((ready) => between.listen(0, server.hostname, ready));
    const at = `http://${server.hostname}:${(between.address() as AddressInfo).port}`;
    try {
      await becomes(page.context(), at, await founderAgain(baseURL!));
      await page.goto(`${at}/settings`);
      const files = await keepOne(page);
      await page.evaluate(
        (url) => void fetch(url).catch(() => {}),
        `/api/attachments/${channel.files["dance.gif"]}?late`,
      );
      await expect.poll(() => held).toBe(true);
      await page.getByRole("button", { name: "Sign out", exact: true }).first().click();
      await page.waitForURL(/signin/);
      await expect.poll(files).toEqual([]);
      release();
      await settle(page);
      expect(await files()).toEqual([]);
    } finally {
      between.closeAllConnections();
      between.close();
    }
  });
});
