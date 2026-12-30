import { mkdirSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { join } from "node:path";

import { expect, type Locator, type Page, test } from "@playwright/test";

import { violations } from "./axe.helpers";
import { sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * Reading a code: with the camera, from a picture, or as a pasted link. What is
 * found is shown with one button, and nothing happens before it is pressed.
 *
 * Every camera here is pretended. Chromium shows a file as its own; the other
 * two have no such thing, and are given a drawing in its place, so in them this
 * says nothing about asking for the camera.
 */

const { encode } = createRequire(join(import.meta.dirname, "../../../packages/ui/package.json"))(
  "uqr",
) as {
  encode: (text: string, options: { ecc: "M"; border: number }) => { data: boolean[][] };
};
const squares = (text: string) => encode(text, { ecc: "M", border: 4 }).data;

const BASE = process.env.BARAZA_TEST_URL ?? "http://127.0.0.1:8099";
/** What the camera sees all the time. */
const SEEN = `${BASE}/u/neighbour`;
const SECRET = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const THERE = "https://mybaraza.example";

/** A code as a film of one picture, in the plainest form Chromium reads. */
function film(text: string, folder: string): string {
  const [width, height, size] = [640, 480, 10];
  const code = squares(text);
  const left = Math.floor((width - code.length * size) / 2);
  const top = Math.floor((height - code.length * size) / 2);
  const light = Buffer.alloc(width * height, 200);
  code.forEach((row, y) =>
    row.forEach((dark, x) => {
      for (let line = 0; line < size; line++) {
        const at = (top + y * size + line) * width + left + x * size;
        light.fill(dark ? 30 : 235, at, at + size);
      }
    }),
  );
  mkdirSync(folder, { recursive: true });
  const file = join(folder, "camera.y4m");
  const frame = [Buffer.from("FRAME\n"), light, Buffer.alloc((width * height) / 2, 128)];
  const head = `YUV4MPEG2 W${width} H${height} F10:1 Ip A1:1 C420jpeg\n`;
  writeFileSync(file, Buffer.concat([Buffer.from(head), ...frame, ...frame]));
  return file;
}

test.use({
  // So that what is answered below in the server's place is what the page is given.
  serviceWorkers: "block",
  launchOptions: [
    async ({ browserName }, use, { project }) =>
      use(
        browserName === "chromium"
          ? {
              args: [
                "--use-fake-device-for-media-stream",
                "--use-fake-ui-for-media-stream",
                `--use-file-for-fake-video-capture=${film(SEEN, project.outputDir)}`,
              ],
            }
          : {},
      ),
    { scope: "worker" },
  ],
});

/** A drawing in the camera's place, where the browser pretends none. */
async function withCamera(page: Page, browserName: string) {
  if (browserName === "chromium") return;
  await page.addInitScript((code) => {
    MediaDevices.prototype.getUserMedia = async () => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = code.length * 10;
      const context = canvas.getContext("2d")!;
      const draw = () =>
        code.forEach((row, y) =>
          row.forEach((dark, x) => {
            context.fillStyle = dark ? "#000" : "#fff";
            context.fillRect(x * 10, y * 10, 10, 10);
          }),
        );
      draw();
      setInterval(draw, 100);
      return canvas.captureStream(10);
    };
  }, squares(SEEN));
}

/** Keeps every track the page is given, to be asked about afterwards. */
const watchCamera = (page: Page) =>
  page.addInitScript(() => {
    const kept: MediaStreamTrack[] = [];
    Object.assign(window, { tracksGiven: kept });
    const ask = MediaDevices.prototype.getUserMedia;
    MediaDevices.prototype.getUserMedia = async function (wanted) {
      const stream = await ask.call(this, wanted);
      kept.push(...stream.getTracks());
      return stream;
    };
  });
const tracks = (page: Page) =>
  page.evaluate(() =>
    (window as unknown as { tracksGiven: MediaStreamTrack[] }).tracksGiven.map((t) => t.readyState),
  );

/** Every address the page asks for, and what it changes anywhere. */
function watchRequests(page: Page) {
  const asked: string[] = [];
  const changed: string[] = [];
  page.on("request", (each) => {
    if (/^(data|blob):/.test(each.url())) return;
    asked.push(each.url());
    if (each.method() !== "GET") changed.push(`${each.method()} ${each.url()}`);
  });
  return { asked, changed };
}

const opener = (page: Page) => page.locator("[data-scan]");
const dialog = (page: Page) => page.getByRole("dialog", { name: "Scan a code" });
const found = (page: Page) => dialog(page).locator("[data-scanned]");
/** What was found leads: beside the way back there is one button, or none. */
const buttons = async (page: Page) => {
  await expect(found(page).getByRole("button", { name: "Scan again" })).toBeVisible();
  const all = await found(page).locator("button, a").allInnerTexts();
  return all.map((each) => each.trim()).filter((each) => each !== "Scan again");
};

async function open(page: Page) {
  await page.goto("/");
  await opener(page).click();
  await expect(dialog(page)).toBeVisible();
}

/** As on a computer with no camera, so that only what is given here is read. */
const noCamera = (page: Page) =>
  page.evaluate(() => {
    MediaDevices.prototype.getUserMedia = () =>
      Promise.reject(new DOMException("no", "NotFoundError"));
  });
async function openWithout(page: Page) {
  await page.goto("/");
  await noCamera(page);
  await opener(page).click();
  await expect(dialog(page)).toBeVisible();
}

async function paste(page: Page, text: string) {
  await dialog(page).getByLabel("Paste a link").fill(text);
  await dialog(page).getByRole("button", { name: "Continue" }).click();
}

/** A code as somebody photographs one: grey around it, and not straight. */
async function photograph(page: Page, text: string): Promise<Buffer> {
  const base64 = await page.evaluate((code) => {
    const canvas = document.createElement("canvas");
    canvas.width = 1200;
    canvas.height = 1600;
    const context = canvas.getContext("2d")!;
    context.fillStyle = "#8a7f70";
    context.fillRect(0, 0, 1200, 1600);
    context.translate(600, 800);
    context.rotate(0.2);
    const size = 700 / code.length;
    context.translate(-350, -350);
    code.forEach((row, y) =>
      row.forEach((dark, x) => {
        context.fillStyle = dark ? "#222" : "#eee";
        context.fillRect(x * size, y * size, size + 0.5, size + 0.5);
      }),
    );
    return canvas.toDataURL("image/png").split(",")[1]!;
  }, squares(text));
  return Buffer.from(base64, "base64");
}

async function choose(page: Page, buffer: Buffer, mimeType = "image/png") {
  const [chooser] = await Promise.all([
    page.waitForEvent("filechooser"),
    dialog(page).getByRole("button", { name: "Choose a picture" }).click(),
  ]);
  await chooser.setFiles({ name: "code.png", mimeType, buffer });
}

test("the camera reads a code, stops, and nothing happens until the button is pressed", async ({
  page,
  browserName,
  baseURL,
}) => {
  await sessionOf(baseURL!, "neighbour");
  await withCamera(page, browserName);
  await watchCamera(page);
  await page.goto("/");
  await expect(opener(page)).toBeVisible();
  const { asked, changed } = watchRequests(page);
  const before = page.url();

  await opener(page).click();
  await expect(found(page).getByRole("heading", { name: "neighbour" })).toBeFocused();
  expect(await buttons(page)).toEqual(["Message neighbour"]);
  expect(await tracks(page)).toEqual(["ended"]);
  await expect(dialog(page).locator("video")).toHaveCount(0);
  expect(await violations(page)).toEqual([]);

  expect(page.url()).toBe(before);
  expect(changed).toEqual([]);
  // The reader came from here, and only now; nothing went anywhere else.
  expect(asked.filter((each) => each.endsWith(".wasm"))).toHaveLength(1);
  expect(asked.filter((each) => new URL(each).origin !== new URL(baseURL!).origin)).toEqual([]);

  await found(page).getByRole("button", { name: "Message neighbour" }).click();
  await expect(page).toHaveURL(/\/u\/neighbour$/);
  await expect(page.getByRole("button", { name: "Message", exact: true })).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
});

test("the reader is not fetched, or fetched ahead, before the scanner is opened", async ({
  page,
}) => {
  const { asked } = watchRequests(page);
  await page.goto("/");
  await expect(opener(page)).toBeVisible();
  await page.waitForLoadState("networkidle");
  expect(asked.filter((each) => each.endsWith(".wasm"))).toEqual([]);
});

test("a photograph of an invitation is read here, and its secret goes nowhere", async ({
  page,
  baseURL,
}) => {
  await openWithout(page);
  const { asked } = watchRequests(page);
  const logged: string[] = [];
  page.on("console", (each) => logged.push(each.text()));

  await choose(page, await photograph(page, `${baseURL}/invite/${SECRET}`));
  await expect(found(page).getByRole("heading")).toContainText("You have been invited to");
  expect(await buttons(page)).toEqual(["Open the invitation"]);
  expect(asked.join()).not.toContain(SECRET);
  expect(await page.locator("body").innerText()).not.toContain(SECRET);

  await found(page).getByRole("button", { name: "Open the invitation" }).click();
  await expect(page).toHaveURL(new RegExp(`/invite/${SECRET}$`));
  await expect(page.getByRole("alert")).toContainText("This invitation can't be used.");
  expect(logged.join()).not.toContain(SECRET);
  // Nor is it kept for later.
  const kept = await page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }]),
  );
  expect(kept).not.toContain(SECRET);
});

test("a picture with no code, and one that is none, leave the scanner as it was", async ({
  page,
}) => {
  await openWithout(page);
  const plain = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 300;
    return canvas.toDataURL("image/png").split(",")[1]!;
  });
  await choose(page, Buffer.from(plain, "base64"));
  await expect(dialog(page).getByRole("alert")).toContainText("No code was found");
  await choose(page, Buffer.from("not a picture"));
  await expect(dialog(page).getByRole("alert")).toContainText("could not be opened");
  await paste(page, `${THERE}/u/neema`);
  await expect(found(page)).toBeVisible();
});

test("a channel here is joined from its own page", async ({ page, request, baseURL }) => {
  const rooms = await (await request.get("/api/rooms", { headers: asFounder() })).json();
  const general = rooms.find((each: { slug: string }) => each.slug === "general");
  await openWithout(page);
  await paste(page, `${baseURL}/rooms/${general.id}`);
  await expect(found(page).getByRole("heading", { name: general.name })).toBeVisible();
  expect(await buttons(page)).toEqual([`Open ${general.name}`]);
  await found(page)
    .getByRole("button", { name: `Open ${general.name}` })
    .click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${general.id}$`));
});

test("what is on another baraza names it, and asks nothing of it", async ({ page }) => {
  await openWithout(page);
  const { asked, changed } = watchRequests(page);
  const room = "0199f6f2-3c1e-7d5a-9a43-0d6d7b0f2c11";
  const cases: [string, string][] = [
    [`${THERE}/u/neema`, "neema is on mybaraza.example"],
    [`${THERE}/rooms/${room}`, "A channel on mybaraza.example"],
    [`${THERE}/invite/${SECRET}`, "An invitation from mybaraza.example"],
  ];
  for (const [link, says] of cases) {
    await paste(page, link);
    await expect(found(page).getByRole("heading", { name: says })).toBeVisible();
    expect(await buttons(page)).toEqual(["Open mybaraza.example"]);
    const way = found(page).getByRole("link");
    await expect(way).toHaveAttribute("href", link);
    await expect(way).toHaveAttribute("rel", "noopener noreferrer");
    await found(page).getByRole("button", { name: "Scan again" }).click();
  }
  expect(await violations(page)).toEqual([]);
  expect(asked.filter((each) => each.includes("mybaraza"))).toEqual([]);
  expect(asked.join()).not.toContain(SECRET);
  expect(changed).toEqual([]);
});

test("anything else is text, and is not a way anywhere", async ({ page }) => {
  await openWithout(page);
  const { asked } = watchRequests(page);
  for (const text of [
    "javascript:alert(document.cookie)",
    `https://mybaraza.example@evil.example/u/neema`,
    `${THERE}/u/neema/settings`,
    `https://${"a".repeat(10_000)}`,
  ]) {
    await paste(page, text);
    await expect(
      found(page).getByRole("heading", { name: "This isn't a Baraza code" }),
    ).toBeFocused();
    await expect(found(page).getByLabel("What the code says")).toHaveValue(text);
    expect(await buttons(page)).toEqual([]);
    await expect(found(page).getByRole("link")).toHaveCount(0);
    expect(await violations(page)).toEqual([]);
    await found(page).getByRole("button", { name: "Scan again" }).click();
  }
  await paste(page, THERE);
  await expect(found(page).getByRole("heading", { name: "This is a web address" })).toBeVisible();
  expect(await buttons(page)).toEqual([]);
  expect(asked.filter((each) => /mybaraza|evil/.test(each))).toEqual([]);
});

/** Whatever the camera did, a link can be pasted. */
async function othersStillWork(page: Page) {
  await expect(dialog(page).locator("video")).toHaveCount(0);
  await expect(dialog(page).getByRole("button", { name: "Choose a picture" })).toBeEnabled();
  await paste(page, `${THERE}/u/neema`);
  await expect(found(page).getByRole("heading")).toHaveText("neema is on mybaraza.example");
}

for (const [what, name, says] of [
  ["refused", "NotAllowedError", "The camera was not allowed."],
  ["missing", "NotFoundError", "The camera could not be opened."],
  ["in use by another application", "NotReadableError", "The camera could not be opened."],
] as const)
  test(`a camera that is ${what} leaves the other two choices`, async ({ page }) => {
    await page.addInitScript((name) => {
      MediaDevices.prototype.getUserMedia = () => Promise.reject(new DOMException("no", name));
    }, name);
    await open(page);
    await expect(dialog(page).getByRole("status")).toContainText(says);
    await othersStillWork(page);
  });

test("no camera is offered where the browser gives none", async ({ page }) => {
  await page.addInitScript(() =>
    Object.defineProperty(Navigator.prototype, "mediaDevices", { get: () => undefined }),
  );
  await open(page);
  await expect(dialog(page).getByRole("status")).toHaveText(
    "Choose a picture of the code, or paste its link.",
  );
  await othersStillWork(page);
});

/** A camera that is on and never shows anything, which is a way they fail. */
const showNothing = (page: Page) =>
  page.addInitScript(() => {
    MediaDevices.prototype.getUserMedia = async () => {
      const canvas = document.createElement("canvas");
      canvas.getContext("2d");
      return canvas.captureStream();
    };
    Object.defineProperty(HTMLMediaElement.prototype, "srcObject", { set() {} });
  });

test("a camera that shows nothing within five seconds is given up on", async ({ page }) => {
  await showNothing(page);
  await watchCamera(page);
  await open(page);
  await expect(dialog(page).locator("video")).toBeVisible();
  await expect(dialog(page).getByRole("status")).toContainText("shows no picture", {
    timeout: 7000,
  });
  expect(await tracks(page)).toEqual(["ended"]);
  await othersStillWork(page);
});

test("a camera that does not begin when it is first shown is shown again", async ({
  page,
  browserName,
}) => {
  await withCamera(page, browserName);
  await watchCamera(page);
  await page.addInitScript(() => {
    const shown = Object.getOwnPropertyDescriptor(HTMLMediaElement.prototype, "srcObject")!;
    let first = true;
    Object.defineProperty(HTMLMediaElement.prototype, "srcObject", {
      ...shown,
      set(stream) {
        if (!first) shown.set!.call(this, stream);
        first = false;
      },
    });
  });
  await open(page);
  await expect(found(page).getByRole("heading")).toHaveText("neighbour");
  expect(await tracks(page)).toEqual(["ended"]);
});

test("the camera goes off on closing, on another page, and when it is allowed too late", async ({
  page,
}) => {
  await showNothing(page);
  await watchCamera(page);
  await page.goto("/");
  const video = dialog(page).locator("video");

  await opener(page).click();
  await expect(video).toBeVisible();
  await expect.poll(() => tracks(page)).toEqual(["live"]);
  await page.keyboard.press("Escape");
  await expect(dialog(page)).toHaveCount(0);
  await expect(opener(page)).toBeFocused();
  expect(await tracks(page)).toEqual(["ended"]);

  // Another page of the application, with the scanner still open over this one.
  await opener(page).click();
  await expect.poll(() => tracks(page)).toEqual(["ended", "live"]);
  await goTo(page, "/help");
  await expect(dialog(page)).toHaveCount(0);
  await expect.poll(() => tracks(page)).toEqual(["ended", "ended"]);

  // Allowed only once the scanner is closed.
  await page.goto("/");
  await page.evaluate(() => {
    const ask = MediaDevices.prototype.getUserMedia;
    MediaDevices.prototype.getUserMedia = async function (wanted) {
      await new Promise((allow) => Object.assign(window, { allow }));
      return ask.call(this, wanted);
    };
  });
  await opener(page).click();
  await page.waitForFunction(() => "allow" in window);
  await dialog(page).getByRole("button", { name: "Close" }).click();
  await expect(dialog(page)).toHaveCount(0);
  await page.evaluate(() => (window as unknown as { allow: () => void }).allow());
  await expect.poll(() => tracks(page)).toEqual(["ended"]);
});

test("a link can be pasted where the reader cannot be fetched", async ({ page }) => {
  await page.route("**/*.wasm", (route) => route.abort());
  await openWithout(page);
  await choose(page, await photograph(page, `${THERE}/u/neema`));
  await expect(dialog(page).getByRole("alert")).toContainText("Codes can't be read right now.");
  await page.unroute("**/*.wasm");
  await choose(page, await photograph(page, `${THERE}/u/neema`));
  await expect(found(page).getByRole("heading")).toHaveText("neema is on mybaraza.example");
});

test("your own code is one press away, and the scanner comes back after it", async ({ page }) => {
  await page.route("**/api/server", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      json: { ...(await response.json()), canonicalAddress: "chat.example.org" },
    });
  });
  await openWithout(page);
  await dialog(page).getByRole("button", { name: "My code" }).click();
  await expect(page.getByText("https://chat.example.org/u/founder")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog(page)).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(opener(page)).toBeFocused();
});

/** Goes to another page as a link or the browser's own button does, without a load. */
const goTo = (page: Page, path: string) =>
  page.evaluate((path) => {
    history.pushState({ ...history.state }, "", path);
    dispatchEvent(new PopStateEvent("popstate", { state: history.state }));
  }, path);

test("a page that looks quite different does not leave the scanner to come back", async ({
  page,
  baseURL,
}) => {
  await sessionOf(baseURL!, "neighbour");
  await showNothing(page);
  await watchCamera(page);
  await page.goto("/");
  await opener(page).click();
  await expect.poll(() => tracks(page)).toEqual(["live"]);

  await goTo(page, "/u/neighbour");
  await expect(page.getByRole("button", { name: "Message", exact: true })).toBeVisible();
  await expect.poll(() => tracks(page)).toEqual(["ended"]);
  await goTo(page, "/");
  await expect(opener(page)).toBeVisible();
  // As long as it takes for the scanner to be fetched and to ask for the camera.
  await page.waitForTimeout(1500);
  await expect(dialog(page)).toHaveCount(0);
  expect(await tracks(page)).toEqual(["ended"]);
});

test("the camera goes off as somebody leaves, and not once the next page is there", async ({
  page,
}) => {
  await showNothing(page);
  await watchCamera(page);
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await opener(page).click();
  await expect.poll(() => tracks(page)).toEqual(["live"]);

  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  let waited = false;
  await page.route("**/_nuxt/*.js", async (route) => {
    waited = true;
    await held;
    await route.continue();
  });
  // Nothing on this page leads there, so it is not here yet.
  await goTo(page, "/servers/mybaraza.example");
  await expect.poll(() => waited).toBe(true);
  await expect.poll(() => tracks(page)).toEqual(["ended"]);
  const before = page.getByRole("heading", { name: "Karibu, founder" });
  await expect(before).toBeVisible();
  answer();
  await expect(before).toHaveCount(0);
});

test("the button to another baraza opens it beside this one", async ({ page, context }) => {
  // Whatever is asked for there is answered here: nothing of this leaves the machine.
  await context.route(`${THERE}/**`, (route) =>
    route.fulfill({ contentType: "text/html", body: "<h1>Another baraza</h1>" }),
  );
  await openWithout(page);
  await paste(page, `${THERE}/u/neema`);
  const [tab] = await Promise.all([
    context.waitForEvent("page"),
    found(page).getByRole("link", { name: "Open mybaraza.example" }).click(),
  ]);
  await expect(tab.getByRole("heading", { name: "Another baraza" })).toBeVisible();
  expect(tab.url()).toBe(`${THERE}/u/neema`);
  expect(await tab.evaluate(() => [window.opener, document.referrer])).toEqual([null, ""]);
  await expect(dialog(page)).toHaveCount(0);
  await expect(opener(page)).toBeVisible();
});

test("the camera can be tried again once it is allowed", async ({ page }) => {
  await showNothing(page);
  await watchCamera(page);
  await page.goto("/");
  await page.evaluate(() => {
    const ask = MediaDevices.prototype.getUserMedia;
    MediaDevices.prototype.getUserMedia = () => {
      MediaDevices.prototype.getUserMedia = ask;
      return Promise.reject(new DOMException("no", "NotAllowedError"));
    };
  });
  await opener(page).click();
  await expect(dialog(page).getByRole("status")).toContainText("The camera was not allowed.");
  expect(await violations(page)).toEqual([]);
  await dialog(page).getByRole("button", { name: "Try the camera again" }).click();
  await expect(dialog(page).locator("video")).toBeVisible();
  await expect(dialog(page)).toBeFocused();
  await expect(dialog(page).getByRole("button", { name: "Try the camera again" })).toHaveCount(0);
  await expect.poll(() => tracks(page)).toEqual(["live"]);
});

test("a picture read while somebody shows their own code changes nothing", async ({ page }) => {
  await page.route("**/api/server", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      json: { ...(await response.json()), canonicalAddress: "chat.example.org" },
    });
  });
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/*.wasm", async (route) => {
    await held;
    await route.continue();
  });
  await openWithout(page);
  await choose(page, await photograph(page, `${THERE}/u/neema`));
  await dialog(page).getByRole("button", { name: "My code" }).click();
  const mine = page.getByText("https://chat.example.org/u/founder");
  await expect(mine).toBeVisible();
  const read = page.waitForResponse("**/*.wasm");
  answer();
  await (await read).finished();
  await page.waitForTimeout(1500);
  await page.keyboard.press("Escape");
  await expect(mine).toHaveCount(0);
  await expect(dialog(page)).toBeFocused();
  await expect(found(page)).toHaveCount(0);
  await expect(dialog(page).getByLabel("Paste a link")).toBeVisible();
});

test("the reader is not among what an installed application fetches ahead", async ({
  page,
  request,
}) => {
  await openWithout(page);
  const scripts: string[] = [];
  page.on("response", async (each) => {
    if (!each.url().endsWith(".js")) return;
    if ((await each.text()).includes("data_matrix")) scripts.push(each.url());
  });
  await choose(page, await photograph(page, `${THERE}/u/neema`));
  await expect(found(page)).toBeVisible();
  await expect.poll(() => scripts.length).toBeGreaterThan(0);
  const ahead = await (await request.get("/sw.js")).text();
  // It is a list of such names, and this is not one of them.
  expect(ahead).toMatch(/_nuxt\/[\w-]+\.js/);
  for (const each of scripts) expect(ahead).not.toContain(new URL(each).pathname.slice(1));
  expect(ahead).not.toContain(".wasm");
});

test("it opens from the command list and works by keyboard, in Swahili, on a phone", async ({
  page,
  baseURL,
}) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await page.context().addCookies([{ name: "user-locale", value: "sw", url: baseURL! }]);
  await page.goto("/");
  await expect(page.locator("main")).toBeVisible();
  await noCamera(page);
  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.getByRole("dialog");
  await expect(palette.getByRole("textbox")).toBeFocused();
  await page.keyboard.type("skani");
  await expect(palette.getByRole("button").first()).toHaveText("Skani code");
  await page.keyboard.press("Enter");
  const scanner = page.getByRole("dialog", { name: "Skani code" });
  await expect(scanner).toBeFocused();

  const names: string[] = [];
  const name = (at: Locator) =>
    at.evaluate((el) =>
      (
        el.getAttribute("aria-label") ??
        (el as HTMLInputElement).labels?.[0]?.textContent ??
        el.textContent!
      ).trim(),
    );
  for (let press = 0; press < 3; press++) {
    await page.keyboard.press("Tab");
    names.push(await name(page.locator(":focus")));
  }
  expect(names).toEqual(["Funga", "Jaribu kamera tena", "Chagua picha"]);
  for (const control of await scanner.locator("button:visible, input:visible").all())
    expect((await control.boundingBox())!.height).toBeGreaterThanOrEqual(44);

  await scanner.getByLabel("Bandika link").focus();
  await page.keyboard.type(`https://${"m".repeat(60)}.example/u/neema`);
  await page.keyboard.press("Enter");
  await expect(scanner.getByRole("heading", { name: "neema yuko" })).toBeFocused();
  // The longest name there can be does not push anything off the screen.
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  const box = (await scanner.getByRole("link").boundingBox())!;
  expect(box.x + box.width).toBeLessThanOrEqual(360);
  expect(await violations(page)).toEqual([]);
});

test("closing it gives the keyboard a place again, opened from the command list too", async ({
  page,
}) => {
  await page.goto("/");
  await expect(opener(page)).toBeVisible();
  await noCamera(page);
  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.getByRole("dialog");
  await expect(palette.getByRole("textbox")).toBeFocused();
  await page.keyboard.type("scan a code");
  await expect(palette.getByRole("button").first()).toHaveText("Scan a code");
  await page.keyboard.press("Enter");
  await expect(dialog(page)).toBeFocused();
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await expect(dialog(page)).toHaveCount(0);
  await expect(opener(page)).toBeFocused();
});
