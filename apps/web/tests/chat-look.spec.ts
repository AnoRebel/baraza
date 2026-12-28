import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { SEEN } from "./introductions";
import { png } from "./media.helpers";
import { becomes, pageOf, type Session, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * How somebody has their own chats look, checked in a browser: what a colour
 * does to everything inside a bubble, and a picture to the words on it, is for
 * the cascade to say and cannot be read from the source.
 *
 * The reader is the neighbour, so the founder writes everybody else's messages.
 */

// Each of these loads the conversation several times over.
test.describe.configure({ timeout: 120_000 });

const run = Date.now().toString(36);
const LOOK = "/api/me/preferences/chats";
const PICTURE = "/api/me/chat-background";
const plain = {
  mine: "",
  others: "",
  background: "",
  colour: "",
  pattern: "",
  strength: 40,
};
const shades = { pale: "#ffe4b5", mid: "#e0527a", dark: "#14213d" };

let outside: APIRequestContext;
let founder: Record<string, string>;
let reader: Session;
let room: string;
let full: string;
let thread: string;

async function send(
  method: "post" | "put" | "patch" | "delete",
  path: string,
  data?: unknown,
  headers = founder,
) {
  const response = await outside[method](path, { headers, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  const text = await response.text();
  return text ? JSON.parse(text) : undefined;
}

/** The reader's look, as it would arrive from another device. */
const wear = (look: Partial<typeof plain>) =>
  send("put", LOOK, { ...plain, ...look }, reader.headers);

async function keepPicture(colour: [number, number, number]): Promise<string> {
  const image = png(colour, 1200, 800).toString("base64");
  return (await send("put", PICTURE, { image }, reader.headers)).url;
}

/** Everything a bubble may hold that the server will put there. */
const parts = [
  "A [link](https://example.com), `short code` and **strong** words",
  "",
  "> a quote",
  "",
  "```js",
  "const block = 'of code';",
  "```",
].join("\n");

test.beforeAll(async ({ baseURL }) => {
  outside = await playwrightRequest.newContext({ baseURL: baseURL! });
  founder = asFounder();
  reader = await sessionOf(baseURL!, "neighbour");

  const slug = `look-${run}`;
  room = (await send("post", "/api/rooms", { slug, name: slug, topic: "How chats look" })).id;
  await send("post", `/api/rooms/${room}/join`, {}, reader.headers);
  const at = `/api/rooms/${room}/messages`;
  for (const headers of [founder, reader.headers]) {
    const { id } = await send(
      "post",
      at,
      { body: parts, actions: [{ name: "yes", label: "Yes" }] },
      headers,
    );
    await send(
      "patch",
      `${at}/${encodeURIComponent(id)}`,
      { body: `${parts}\n\nand a last line` },
      headers,
    );
    await send(
      "put",
      `${at}/${encodeURIComponent(id)}/lifetime`,
      { kind: "after_sending", seconds: 86_400 },
      headers,
    );
    if (headers === founder) full = id;
    else thread = id;
  }
  await send("put", `${at}/${encodeURIComponent(full)}/pin`, { pinned: true });
  await send(
    "put",
    `${at}/${encodeURIComponent(full)}/reactions`,
    { emoji: "👍", present: true },
    reader.headers,
  );
  for (const [headers, body] of [
    [founder, "a reply of theirs"],
    [reader.headers, "a reply of the reader's"],
  ] as const) {
    const replies = `/api/rooms/${room}/threads/${encodeURIComponent(thread)}/replies`;
    await send("post", replies, { body }, headers);
  }
  const { id: gone } = await send("post", at, { body: "to be deleted" });
  await send("delete", `${at}/${encodeURIComponent(gone)}`);
});

test.afterAll(async () => {
  await outside.delete(PICTURE, { headers: reader.headers });
  await wear({});
  // Opened offline, a page cannot tell which introductions were given, and
  // gives them again. The checks after these are not to find one.
  await send("put", "/api/me/preferences/tours", SEEN, reader.headers);
  await outside.dispose();
});

const timeline = (page: Page) =>
  page.locator("[data-message-id]").first().locator("xpath=ancestor::*[@aria-busy][1]");
const panel = (page: Page) => page.getByRole("complementary", { name: "Thread" });

async function visit(page: Page, mode: "light" | "dark" = "light") {
  await page.addInitScript((chosen) => localStorage.setItem("baraza-theme", chosen), mode);
  // The account's own light or dark is not what is asked about here.
  await page.goto(`/rooms/${room}`);
  await page.locator(`[id="message-${thread}"]`).waitFor();
}

/**
 * The worst-read words in part of a page, as "3.21 the words", among all that
 * can be seen, or the ones over something that cannot be measured.
 */
const worst = (where: Locator): Promise<{ ratio: number; words: string }> =>
  where.evaluate((root) => {
    type Colour = number[];
    const canvas = document.createElement("canvas").getContext("2d", {
      willReadFrequently: true,
    })!;
    const over = (colour: string, ground: Colour, alpha = 1): Colour => {
      canvas.globalAlpha = 1;
      canvas.fillStyle = `rgb(${ground.join()})`;
      canvas.fillRect(0, 0, 1, 1);
      canvas.globalAlpha = alpha;
      canvas.fillStyle = colour;
      canvas.fillRect(0, 0, 1, 1);
      return [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
    };
    const opaque = (colour: string) => {
      canvas.globalAlpha = 1;
      canvas.clearRect(0, 0, 1, 1);
      canvas.fillStyle = colour;
      canvas.fillRect(0, 0, 1, 1);
      return canvas.getImageData(0, 0, 1, 1).data[3] === 255;
    };
    /** What is behind an element, or nothing where that is a picture. */
    const ground = (element: Element | null): Colour | undefined => {
      if (!element) return [255, 255, 255];
      const { backgroundColor, backgroundImage } = getComputedStyle(element);
      if (backgroundImage !== "none") return undefined;
      if (opaque(backgroundColor)) return over(backgroundColor, [0, 0, 0]);
      const under = ground(element.parentElement);
      return under && over(backgroundColor, under);
    };
    const luminance = (colour: Colour) => {
      const [r, g, b] = colour.map((channel) => {
        const value = channel / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
    };
    let found = { ratio: 21, words: "nothing to read" };
    for (const element of [root, ...root.querySelectorAll("*")]) {
      const words = [...element.childNodes]
        .filter((node) => node.nodeType === Node.TEXT_NODE)
        .map((node) => node.textContent!.trim())
        .join(" ")
        .trim();
      if (!words || !element.checkVisibility() || element.closest(".sr-only")) continue;
      let strength = 1;
      for (let at: Element | null = element; at; at = at.parentElement)
        strength *= Number(getComputedStyle(at).opacity);
      if (strength === 0) continue;
      const behind = ground(element);
      const [dark, light] = behind
        ? [
            luminance(behind),
            luminance(over(getComputedStyle(element).color, behind, strength)),
          ].sort((a, b) => a - b)
        : [1, 1];
      const ratio = (light! + 0.05) / (dark! + 0.05);
      if (ratio < found.ratio) found = { ratio, words };
    }
    return found;
  });

async function reads(where: Locator, what: string) {
  const { ratio, words } = await worst(where);
  expect(ratio, `${what}: "${words}"`).toBeGreaterThanOrEqual(4.5);
}

test("nothing chosen sets no style at all", async ({ browser, baseURL }) => {
  await wear({});
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await visit(page);
    const set = await timeline(page).evaluate((it) =>
      it.getAttributeNames().filter((name) => name === "style" || name.startsWith("data-chat")),
    );
    expect(set).toEqual([]);
    await expect(timeline(page)).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(timeline(page)).toHaveCSS("background-image", "none");
  } finally {
    await page.context().close();
  }
});

for (const [name, colour] of Object.entries(shades)) {
  test(`everything in a ${name} bubble can be read`, async ({ browser, baseURL }) => {
    await wear({ mine: colour, others: colour });
    for (const mode of ["light", "dark"] as const) {
      const page = await pageOf(browser, baseURL!, "neighbour");
      // A program's answer to the reader alone, which nothing keeps.
      // Said on every connection the page has, for the conversation has its own.
      const live: { send: (frame: string) => void }[] = [];
      await page.routeWebSocket(/\/api\/live/, (socket) => {
        live.push(socket);
        socket.connectToServer();
      });
      try {
        await visit(page, mode);
        for (const message of [full, thread]) {
          const reply = {
            id: `private-${message}`,
            press: "p",
            message,
            sender: "bot",
            body: "a private answer with `code` in it",
            createdAt: Date.now(),
          };
          const bubble = page.locator(`[id="message-${message}"] [data-slot="bubble"]`);
          // Sent again until the page is listening.
          await expect(async () => {
            const frame = JSON.stringify({ type: "private", roomId: room, payload: reply });
            for (const socket of live) socket.send(frame);
            await expect(bubble).toContainText("a private answer", { timeout: 500 });
          }).toPass();
          for (const part of ["short code", "a quote", "of code", "edited", "left", "Yes"])
            await expect(bubble).toContainText(part);
          await reads(bubble, `${name}, ${mode}`);
        }
        // The colour it was, but for the lightness.
        if (mode === "light" && name !== "mid") {
          const [r, g, b] = [1, 3, 5].map((at) => parseInt(colour.slice(at, at + 2), 16));
          await expect(page.locator(`[id="message-${full}"] [data-slot="bubble"]`)).toHaveCSS(
            "background-color",
            `rgb(${r}, ${g}, ${b})`,
          );
        }
        // A deleted message keeps its look.
        await expect(timeline(page).locator('[data-variant="redacted"]')).toHaveCSS(
          "background-color",
          "rgba(0, 0, 0, 0)",
        );
      } finally {
        await page.context().close();
      }
    }
  });
}

test("words on every background can be read, in a conversation and in a thread", async ({
  browser,
  baseURL,
}) => {
  for (const [mode, picture] of [
    // The wrong way round on purpose, and with nothing laid over them.
    ["dark", [250, 250, 245]],
    ["light", [8, 8, 12]],
  ] as const) {
    await keepPicture([...picture]);
    const page = await pageOf(browser, baseURL!, "neighbour");
    try {
      for (const look of [
        { background: "picture", strength: 100 },
        { background: "colour", colour: shades.mid },
        { background: "pattern", pattern: "weave" },
      ]) {
        await wear({ mine: shades.dark, ...look });
        await visit(page, mode);
        await page
          .locator(`[id="message-${thread}"]`)
          .getByRole("button", { name: /2 replies/ })
          .click();
        await expect(panel(page).getByText("a reply of theirs")).toBeVisible();
        for (const where of [timeline(page), panel(page).locator("[data-chat-ground]")]) {
          await expect(where).toHaveAttribute("data-chat-ground", look.pattern ?? look.background);
          await reads(where, `${look.background}, ${mode}`);
          // Behind what scrolls rather than in it, so it stays where it is.
          await expect(where).toHaveCSS("background-attachment", /^scroll(, scroll)*$/);
        }
        await reads(page.locator("footer").first(), `under it, ${mode}`);
      }
    } finally {
      await page.context().close();
    }
  }
});

test("what is pressed on a background still shows where it is", async ({ browser, baseURL }) => {
  await keepPicture([250, 250, 245]);
  await wear({ background: "picture", strength: 100 });
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await visit(page, "dark");
    await expect(timeline(page)).toHaveAttribute("data-chat-ground", "picture");
    // The backing is a shadow, as a focus ring is, so it goes behind a control
    // and never on one.
    await expect(page.locator(":is(a, button, input, [tabindex='0'])[data-on-ground]")).toHaveCount(
      0,
    );

    const replies = page
      .locator(`[id="message-${thread}"]`)
      .getByRole("button", { name: /2 replies/ });
    const look = () =>
      replies.evaluate((button) => {
        const { backgroundColor, boxShadow } = getComputedStyle(button);
        return { backgroundColor, boxShadow };
      });
    const before = await look();
    await page.keyboard.press("Tab");
    await replies.focus();
    await expect(replies).toHaveCSS("box-shadow", /0px 0px 0px 2px/);
    await replies.hover();
    await expect.poll(async () => (await look()).backgroundColor).not.toBe(before.backgroundColor);
    await reads(replies, "pointed at");
  } finally {
    await page.context().close();
  }
});

test("a device's own set of colours has no picture and no pattern", async ({
  browser,
  baseURL,
}) => {
  await keepPicture([250, 250, 245]);
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await page.emulateMedia({ forcedColors: "active" });
    for (const look of [
      { background: "picture", strength: 100 },
      { background: "pattern", pattern: "waves" },
    ]) {
      await wear(look);
      await visit(page);
      await expect(timeline(page)).toHaveAttribute(
        "data-chat-ground",
        look.pattern ?? look.background,
      );
      test.skip(
        !(await page.evaluate(() => matchMedia("(forced-colors: active)").matches)),
        "this browser has no such setting",
      );
      await expect(timeline(page)).toHaveCSS("background-image", "none");
    }
  } finally {
    await page.context().close();
  }
});

test("a message waiting to be sent can be read, and says that it waits", async ({
  browser,
  baseURL,
}) => {
  for (const look of [{}, { mine: shades.pale }, { mine: shades.mid }, { mine: shades.dark }]) {
    await wear(look);
    const page = await pageOf(browser, baseURL!, "neighbour");
    try {
      await visit(page);
      await page.route(`**/api/rooms/${room}/messages`, (route) =>
        route.request().method() === "POST" ? route.abort() : route.continue(),
      );
      await page.getByRole("textbox", { name: /message/i }).fill("not gone yet");
      await page.keyboard.press("Enter");
      await expect(page.getByText("waiting to send").first()).toBeVisible();
      const bubble = page.locator('[data-slot="bubble"]').filter({ hasText: "not gone yet" });
      await reads(bubble, `waiting, ${look.mine ?? "nothing chosen"}`);
    } finally {
      await page.context().close();
    }
  }
});

test("high contrast shows none of it", async ({ browser, baseURL }) => {
  await keepPicture([250, 250, 245]);
  await wear({ mine: shades.pale, others: shades.dark, background: "picture", strength: 100 });
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await visit(page);
    await expect(timeline(page)).toHaveAttribute("data-chat-ground", "picture");
    const drawn = () =>
      timeline(page).evaluate((root) =>
        [root, ...root.querySelectorAll('[data-slot="bubble"], [data-on-ground], code')].map(
          (it) => {
            const { backgroundColor, backgroundImage, boxShadow, color } = getComputedStyle(it);
            return [backgroundColor, backgroundImage, boxShadow, color];
          },
        ),
      );
    const settled = () => page.waitForTimeout(500);
    await page.evaluate(() => document.documentElement.setAttribute("data-contrast", "more"));
    await settled();
    const withLook = await drawn();
    await timeline(page).evaluate((it) => {
      for (const name of ["mine", "others", "ground"]) it.removeAttribute(`data-chat-${name}`);
    });
    await settled();
    expect(withLook).toEqual(await drawn());
  } finally {
    await page.context().close();
  }
});

/** Notes what the messages were first drawn on, before anything can change it. */
const noteFirst = (page: Page) =>
  page.addInitScript(() => {
    new MutationObserver((_, watching) => {
      const first = document.querySelector("[data-message-id]")?.closest("[aria-busy]");
      if (!first) return;
      watching.disconnect();
      Object.assign(window, {
        firstDrawn: [...first.attributes]
          .map(({ name }) => name)
          .filter((name) => /chat/.test(name)),
      });
    }).observe(document, { childList: true, subtree: true });
  });
const firstDrawn = (page: Page) =>
  page.evaluate(() => (window as unknown as { firstDrawn: string[] }).firstDrawn);

test("a conversation opens in the kept look, and nobody else's does", async ({
  browser,
  baseURL,
}) => {
  await keepPicture([40, 90, 60]);
  await wear({ mine: shades.dark, background: "picture" });
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await noteFirst(page);
    await visit(page);
    await expect(timeline(page)).toHaveAttribute("data-chat-ground", "picture");

    // Opened again with nothing to be heard from the account.
    await page.route(`**${LOOK}`, (route) => route.abort());
    await page.reload();
    await page.locator(`[id="message-${thread}"]`).waitFor();
    expect(await firstDrawn(page)).toContain("data-chat-mine");
    await expect(timeline(page)).toHaveAttribute("data-chat-ground", "picture");

    // The founder, in the same browser.
    await becomes(page.context(), baseURL!, {
      token: founder.Authorization!.replace("Bearer ", ""),
      headers: {} as Session["headers"],
    });
    await page.reload();
    await page.locator(`[id="message-${thread}"]`).waitFor();
    expect(await firstDrawn(page)).toEqual([]);
    expect(await page.evaluate(() => localStorage.getItem("baraza-chats") ?? "")).not.toContain(
      shades.dark,
    );
  } finally {
    await page.context().close();
  }
});

test("the picture is kept for offline, one at a time, and dropped at sign-out", async ({
  browser,
  baseURL,
}) => {
  const first = await keepPicture([40, 90, 60]);
  await wear({ background: "picture" });
  const page = await pageOf(browser, baseURL!, "neighbour");
  const kept = () =>
    page.evaluate(async () => {
      const found: string[] = [];
      for (const name of await caches.keys())
        for (const { url } of await (await caches.open(name)).keys())
          if (url.includes("chat-background")) found.push(new URL(url).pathname);
      return found;
    });
  try {
    await visit(page);
    await page.evaluate(() => navigator.serviceWorker.ready.then(() => {}));
    await page.reload();
    await page.waitForFunction(() => navigator.serviceWorker.controller !== null);
    await expect.poll(kept).toEqual([first]);

    await page.context().setOffline(true);
    await page.reload();
    await expect(page.locator("[data-chat-ground]")).toHaveAttribute("data-chat-ground", "picture");
    await page.context().setOffline(false);

    const second = await keepPicture([90, 40, 60]);
    await page.reload();
    await expect.poll(kept).toEqual([second]);

    // Signed out elsewhere, which this page hears of as it opens.
    await page.context().clearCookies({ name: "baraza_session" });
    await page.goto("/");
    await page.waitForURL(/signin/);
    await expect.poll(kept).toEqual([]);
    expect(await page.evaluate(() => localStorage.getItem("baraza-chats"))).toBeNull();
    const asked = await page.evaluate((at) => fetch(at).then(({ status }) => status), second);
    expect(asked).toBe(404);
  } finally {
    await page.context().close();
  }
});
