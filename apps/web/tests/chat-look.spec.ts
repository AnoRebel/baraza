import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { violations } from "./axe.helpers";
import { SEEN } from "./introductions";
import { gif, png } from "./media.helpers";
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
  method: "get" | "post" | "put" | "patch" | "delete",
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
  // Asked again for a moment: a message fades in, and is faint until it has.
  await expect(async () => {
    const { ratio, words } = await worst(where);
    expect(ratio, `${what}: "${words}"`).toBeGreaterThanOrEqual(4.5);
  }).toPass({ timeout: 3000 });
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
    await page.route(`**${LOOK}*`, (route) => route.abort());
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

/* ----------------------------------------------------------- choosing it */

const chats = (page: Page) => page.getByRole("region", { name: "Chats", exact: true });
const sample = (page: Page) =>
  chats(page).getByRole("img", { name: "An example of how your chats will look" });
const bubbleOf = (page: Page, side: "mine" | "default") =>
  sample(page).locator(`[data-slot="bubble"][data-variant="${side}"]`);
const held = () => send("get", LOOK, undefined, reader.headers);

async function chooser(page: Page, mode: "light" | "dark" = "light") {
  await page.addInitScript((chosen) => localStorage.setItem("baraza-theme", chosen), mode);
  await page.goto("/settings?tab=appearance");
  await sample(page).waitFor();
}

/** A photograph as a phone keeps it: on its side, with a note to turn it. */
async function sideways(page: Page): Promise<Buffer> {
  const base64 = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 3600;
    canvas.height = 2400;
    const draw = canvas.getContext("2d")!;
    draw.fillStyle = "#0000ff";
    draw.fillRect(0, 0, 3600, 2400);
    // The left of the file, which is the top of the picture.
    draw.fillStyle = "#ff0000";
    draw.fillRect(0, 0, 1800, 2400);
    return canvas.toDataURL("image/jpeg", 0.95).split(",")[1]!;
  });
  const plain = Buffer.from(base64, "base64");
  // One entry, 0x0112 (orientation), which is 6: turned a quarter clockwise.
  const note = Buffer.from(
    "ffe10022457869660000" + "49492a0008000000" + "0100" + "120103000100000006000000" + "00000000",
    "hex",
  );
  return Buffer.concat([plain.subarray(0, 2), note, plain.subarray(2)]);
}

/** The colour behind something, as the screen has it, in whatever way it was written. */
const inRgb = (where: Locator) =>
  where.evaluate((it) => {
    const draw = document.createElement("canvas").getContext("2d")!;
    draw.fillStyle = getComputedStyle(it).backgroundColor;
    draw.fillRect(0, 0, 1, 1);
    return `rgb(${[...draw.getImageData(0, 0, 1, 1).data].slice(0, 3).join(", ")})`;
  });

const pick = async (page: Page, button: string, file: { mimeType: string; buffer: Buffer }) => {
  const opened = page.waitForEvent("filechooser");
  await chats(page).getByRole("button", { name: button }).click();
  await (await opened).setFiles({ name: "chosen", ...file });
};

test("a colour is chosen for each side, seen at once and kept on the account", async ({
  browser,
  baseURL,
}) => {
  await wear({});
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(page);
    await expect(chats(page).getByText("Only you see this.")).toBeVisible();
    for (const part of ["Today", "Neema", "You", "9:12", "Are you coming", "see you there"])
      await expect(sample(page)).toContainText(part);
    await expect(bubbleOf(page, "mine")).toHaveCount(1);
    await expect(bubbleOf(page, "default")).toHaveCount(1);
    // A picture to somebody who does not see it, with nothing in it to press.
    await expect(sample(page).locator("a, button, input, [tabindex]")).toHaveCount(0);

    const names = ["Blue", "Teal", "Green", "Yellow", "Orange", "Pink", "Violet", "Grey"];
    for (const side of ["Your messages", "Everyone else's"]) {
      const group = chats(page).getByRole("group", { name: side });
      for (const name of ["The usual colour", ...names])
        await expect(group.getByRole("button", { name, exact: true })).toBeVisible();
      await expect(group.getByRole("button")).toHaveCount(9);
      await expect(group.getByLabel("Any other colour")).toBeVisible();
    }

    const mine = chats(page).getByRole("group", { name: "Your messages" });
    const theirs = chats(page).getByRole("group", { name: "Everyone else's" });
    const usual = await bubbleOf(page, "default").evaluate(
      (it) => getComputedStyle(it).backgroundColor,
    );
    await mine.getByRole("button", { name: "Violet" }).click();
    await expect(mine.getByRole("button", { name: "Violet" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(bubbleOf(page, "mine")).toHaveCSS("background-color", "rgb(109, 40, 217)");
    await expect(bubbleOf(page, "default")).toHaveCSS("background-color", usual);

    // Seen while the picker is open, and kept once it is closed.
    const any = theirs.getByLabel("Any other colour");
    await any.evaluate((it: HTMLInputElement) => {
      it.value = "#123456";
      it.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await expect(bubbleOf(page, "default")).toHaveCSS("background-color", "rgb(18, 52, 86)");
    expect((await held()).others).toBe("");
    // Closed without choosing, it goes back.
    await any.evaluate((it: HTMLInputElement) => {
      it.focus();
      it.value = "#123456";
      it.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await expect(bubbleOf(page, "default")).toHaveCSS("background-color", "rgb(18, 52, 86)");
    await any.blur();
    await expect(bubbleOf(page, "default")).toHaveCSS("background-color", usual);
    // It opens on the colour in use, so that accepting that changes nothing.
    const violet = mine.getByLabel("Any other colour");
    await violet.focus();
    await expect(violet).toHaveValue("#6d28d9");
    await any.focus();
    await expect
      .poll(() =>
        any.evaluate((it: HTMLInputElement) => {
          const [r, g, b] = [1, 3, 5].map((at) => parseInt(it.value.slice(at, at + 2), 16));
          return `rgb(${r}, ${g}, ${b})`;
        }),
      )
      .toBe(await inRgb(bubbleOf(page, "default")));

    await any.fill("#654321");
    await expect(bubbleOf(page, "default")).toHaveCSS("background-color", "rgb(101, 67, 33)");
    await expect.poll(held).toMatchObject({ mine: "#6d28d9", others: "#654321" });

    await mine.getByRole("button", { name: "The usual colour" }).click();
    await expect.poll(held).toMatchObject({ mine: "", others: "#654321" });
  } finally {
    await page.context().close();
  }

  // Signed in somewhere else.
  const elsewhere = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(elsewhere);
    await expect(bubbleOf(elsewhere, "default")).toHaveCSS("background-color", "rgb(101, 67, 33)");
  } finally {
    await elsewhere.context().close();
  }
});

test("a background is chosen, a picture made smaller and upright, and all of it undone", async ({
  browser,
  baseURL,
}) => {
  await send("delete", PICTURE, undefined, reader.headers);
  await wear({});
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(page);
    const press = (name: string) => chats(page).getByRole("button", { name, exact: true }).click();
    await press("A colour");
    await expect(sample(page)).toHaveCSS("background-color", "rgb(219, 234, 254)");
    await chats(page)
      .getByRole("group", { name: "A colour" })
      .getByRole("button", { name: "Pink" })
      .click();
    await expect(sample(page)).toHaveCSS("background-color", "rgb(252, 231, 243)");
    await press("A pattern");
    await expect(sample(page)).toHaveAttribute("data-chat-ground", "dots");
    for (const [name, pattern] of [
      ["Lines", "lines"],
      ["Waves", "waves"],
      ["Weave", "weave"],
    ] as const) {
      await press(name);
      await expect(sample(page)).toHaveAttribute("data-chat-ground", pattern);
    }

    // None there yet, so it asks for one. Slowly sent, which is said.
    let sent = "";
    await page.route(`**${PICTURE}`, async (route) => {
      sent = (route.request().postDataJSON() as { image: string } | null)?.image ?? "";
      await new Promise((resolve) => setTimeout(resolve, 1000));
      await route.continue();
    });
    await pick(page, "Your picture", { mimeType: "image/jpeg", buffer: await sideways(page) });
    await expect(chats(page).getByText("Sending your picture…")).toBeVisible();
    await expect(sample(page)).toHaveAttribute("data-chat-ground", "picture");
    await expect(chats(page).getByText("Sending your picture…")).toHaveCount(0);
    await page.unroute(`**${PICTURE}`);
    const url = (await held()).picture as string;
    const seen = await page.evaluate(
      async ({ sent, url }) => {
        const measure = async (from: string) => {
          const blob = await (await fetch(from)).blob();
          const picture = await createImageBitmap(blob, { imageOrientation: "none" });
          const draw = new OffscreenCanvas(picture.width, picture.height).getContext("2d")!;
          draw.drawImage(picture, 0, 0);
          const at = (y: number) => [...draw.getImageData(picture.width / 2, y, 1, 1).data];
          return {
            size: [picture.width, picture.height],
            top: at(20)[0]! > 200,
            bottom: at(picture.height - 20)[2]! > 200,
            bytes: blob.size,
          };
        };
        return [await measure(`data:image/jpeg;base64,${sent}`), await measure(url)];
      },
      { sent, url },
    );
    for (const one of seen)
      expect(one).toMatchObject({ size: [1707, 2560], top: true, bottom: true });
    expect(seen[0]!.bytes).toBeLessThan(1_000_000);

    // By keyboard alone.
    const slider = chats(page).getByRole("slider", { name: "How clearly the picture shows" });
    await expect(slider).toHaveValue("40");
    await slider.focus();
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");
    await expect(slider).toHaveAttribute("aria-valuetext", "50%");
    await expect
      .poll(() => sample(page).evaluate((it) => it.style.getPropertyValue("--chat-cover")))
      .toBe("50%");
    await expect.poll(held).toMatchObject({ strength: 50, background: "picture" });

    // What cannot be used is said, and the one before stays.
    const refused = chats(page).getByRole("alert");
    const garbage = { mimeType: "image/jpeg", buffer: Buffer.from("not a picture at all") };
    await pick(page, "Choose a picture", garbage);
    await expect(refused).toHaveText("That picture could not be opened. Try another.");
    await pick(page, "Choose a picture", { mimeType: "image/gif", buffer: gif() });
    await expect(refused).toHaveText("Choose a JPEG, PNG or WebP picture that does not move.");
    await page.route(`**${PICTURE}`, (route) => route.abort());
    await pick(page, "Choose a picture", { mimeType: "image/png", buffer: png([9, 9, 9]) });
    await expect(refused).toHaveText(
      "Your picture was not sent. Check your connection, then try again.",
    );
    await page.unroute(`**${PICTURE}`);
    for (const [status, words] of [
      [413, "This picture is too large for this baraza. Choose a smaller one."],
      [503, "This baraza cannot keep pictures."],
      [429, "Your picture was not sent. Try again in a while."],
      [500, "Your picture was not sent. Try again in a while."],
    ] as const) {
      await page.route(`**${PICTURE}`, (route) => route.fulfill({ status, json: {} }));
      await pick(page, "Choose a picture", { mimeType: "image/png", buffer: png([9, 9, 9]) });
      await expect(refused, `${status}`).toHaveText(words);
      await page.unroute(`**${PICTURE}`);
    }
    await expect(sample(page)).toHaveAttribute("data-chat-ground", "picture");
    expect(await held()).toMatchObject({ picture: url, background: "picture" });

    // Counted among their files, with the way back here to remove it.
    await page.getByRole("tab", { name: "Files" }).click();
    await expect(page.locator("[data-space-used]")).toContainText(
      "The picture behind your chats is counted too.",
    );
    await page.getByRole("link", { name: "Change or remove it" }).click();
    await expect(sample(page)).toBeInViewport();

    // At once, with nothing asked.
    await press("Back to the normal look");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect
      .poll(() =>
        sample(page).evaluate((it) =>
          it.getAttributeNames().filter((name) => /^data-chat-(mine|others|ground)/.test(name)),
        ),
      )
      .toEqual([]);
    await expect.poll(held).toEqual({ ...plain, picture: "" });
    expect((await outside.get(url, { headers: reader.headers })).status()).toBe(404);
    await expect(chats(page).getByRole("button", { name: "Remove the picture" })).toHaveCount(0);
    await page.getByRole("tab", { name: "Files" }).click();
    await expect(page.getByText("The picture behind your chats is counted too.")).toHaveCount(0);
  } finally {
    await page.context().close();
  }
});

test("removing the picture leaves a plain background, and the page where it was", async ({
  browser,
  baseURL,
}) => {
  await keepPicture([40, 90, 60]);
  await wear({ mine: shades.dark, background: "picture" });
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(page);
    await expect(sample(page)).toHaveAttribute("data-chat-ground", "picture");
    const remove = chats(page).getByRole("button", { name: "Remove the picture" });
    const plainOne = chats(page).getByRole("button", { name: "Plain", exact: true });
    const top = async () => (await plainOne.boundingBox())!.y;

    // Not removed, which is said in the words for why. Its address ends in
    // whose picture it is.
    for (const [answer, words] of [
      [500, "The picture was not removed. Try again in a while."],
      [0, "The picture was not removed. Check your connection, then try again."],
    ] as const) {
      await page.route(`**${PICTURE}*`, (route) =>
        answer ? route.fulfill({ status: answer, json: {} }) : route.abort(),
      );
      await remove.click();
      await expect(chats(page).getByRole("alert")).toHaveText(words);
      await page.unroute(`**${PICTURE}*`);
    }

    const before = await top();
    await remove.press("Enter");
    await expect(remove).toHaveCount(0);
    await expect(plainOne).toHaveAttribute("aria-pressed", "true");
    await expect(plainOne).toBeFocused();
    expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(1);
    await expect(sample(page)).not.toHaveAttribute("data-chat-ground");
    await expect.poll(held).toMatchObject({ mine: shades.dark, background: "", picture: "" });
  } finally {
    await page.context().close();
  }
});

test("a look changed on another device is there when the settings open on it", async ({
  browser,
  baseURL,
}) => {
  await send("delete", PICTURE, undefined, reader.headers);
  await wear({});
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(page);
    const tab = (name: string) => page.getByRole("tab", { name }).click();
    const counted = page.getByText("The picture behind your chats is counted too.");
    await tab("Files");
    await expect(page.locator("[data-space-used]")).toBeVisible();
    await expect(counted).toHaveCount(0);

    await wear({ mine: "#6d28d9" });
    await tab("Appearance");
    await expect(bubbleOf(page, "mine")).toHaveCSS("background-color", "rgb(109, 40, 217)");
    await keepPicture([40, 90, 60]);
    await tab("Files");
    await expect(counted).toBeVisible();
  } finally {
    await page.context().close();
  }
});

test("no line of the picture shows through at its full strength", async ({ browser, baseURL }) => {
  await keepPicture([255, 255, 255]);
  await wear({ background: "picture", strength: 10 });
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await chooser(page, "dark");
    await expect(sample(page)).toHaveAttribute("data-chat-ground", "picture");
    // An empty box drawn as the sample is, on black, at sizes that are not whole.
    for (const height of [150.2, 150.4, 150.5, 150.6]) {
      await sample(page).evaluate((it, height) => {
        document.getElementById("alone")?.remove();
        const box = it.cloneNode() as HTMLElement;
        const black = document.createElement("div");
        black.id = "alone";
        black.style.cssText = "position:fixed;inset:0;z-index:999;background:black";
        box.style.cssText += `;position:absolute;left:20px;top:20px;padding:0;width:200.5px;height:${height}px`;
        black.append(box);
        document.body.append(black);
      }, height);
      const clip = { x: 0, y: 0, width: 240, height: 200 };
      const shot = (await page.screenshot({ clip })).toString("base64");
      const brightest = await page.evaluate(async (shot) => {
        const picture = await createImageBitmap(
          await (await fetch(`data:image/png;base64,${shot}`)).blob(),
        );
        const draw = new OffscreenCanvas(picture.width, picture.height).getContext("2d")!;
        draw.drawImage(picture, 0, 0);
        return draw
          .getImageData(0, 0, picture.width, picture.height)
          .data.reduce((most, value, at) => (at % 4 < 3 ? Math.max(most, value) : most), 0);
      }, shot);
      expect(brightest, `${height} high`).toBeLessThan(100);
    }
  } finally {
    await page.context().close();
  }
});

for (const mode of ["light", "dark", "contrast"] as const) {
  test(`choosing it can be used by everybody, ${mode}`, async ({ browser, baseURL }) => {
    await keepPicture([40, 90, 60]);
    const page = await pageOf(browser, baseURL!, "neighbour", {
      viewport: { width: 360, height: 800 },
    });
    try {
      if (mode === "contrast")
        await page.addInitScript(() => localStorage.setItem("baraza-contrast", "more"));
      for (const look of [
        { mine: shades.pale, others: shades.dark, background: "picture", strength: 100 },
        { mine: "#f9a8d4", background: "colour", colour: "#fef9c3" },
        { background: "pattern", pattern: "waves" },
      ]) {
        await wear(look);
        await chooser(page, mode === "light" ? "light" : "dark");
        await expect(sample(page)).toHaveAttribute(
          "data-chat-ground",
          look.pattern ?? look.background,
        );
        await expect(chats(page).getByText(/High contrast is on/)).toHaveCount(
          mode === "contrast" ? 1 : 0,
        );
        if (mode === "contrast") await expect(sample(page)).toHaveCSS("background-image", "none");
        await reads(sample(page), `the sample, ${mode}`);
        await chats(page).evaluate((it) => it.setAttribute("data-part", ""));
        expect(await violations(page, "[data-part]")).toEqual([]);
        const past = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        );
        expect(past, "nothing reaches past a phone's edge").toBeLessThanOrEqual(0);
      }
    } finally {
      await page.context().close();
    }
  });
}
