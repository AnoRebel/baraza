import { readFileSync } from "node:fs";

import { expect, type Locator, type Page, test } from "@playwright/test";

import { violations } from "./axe.helpers";
import { PASSWORD, pageOf, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * A person's code: shown by them, followed by somebody else, and by somebody
 * who is not signed in.
 */

// So that the baraza's address below is the one the page is given.
test.use({ serviceWorkers: "block" });

/** An address that is not the page's, as a desktop's pages have. */
const ADDRESS = "chat.example.org";
const elsewhere = (page: Page) =>
  page.route("**/api/server", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ json: { ...(await response.json()), canonicalAddress: ADDRESS } });
  });

/** The squares of the code on screen: true is dark. */
const squaresShown = (code: Locator) =>
  code.evaluate((svg: SVGSVGElement) => {
    const size = svg.viewBox.baseVal.width;
    const dark = Array.from({ length: size }, () => Array<boolean>(size).fill(false));
    const path = svg.querySelector("path")!.getAttribute("d")!;
    for (const [, x, y, length] of path.matchAll(/M(\d+) (\d+)h(\d+)/g))
      for (let at = 0; at < Number(length); at++) dark[Number(y)]![Number(x) + at] = true;
    return dark;
  });

/** The middle of each of those squares in a saved picture, and what is around them. */
const squaresSaved = (page: Page, png: Buffer, count: number) =>
  page.evaluate(
    async ({ base64, count }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement("canvas");
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext("2d")!;
      context.drawImage(image, 0, 0);
      const { data } = context.getImageData(0, 0, image.width, image.height);
      const dark = (x: number, y: number) => data[(y * image.width + x) * 4]! < 128;
      const anyDark = (from: number, to: number) => {
        for (let y = from; y < to; y++)
          for (let x = 0; x < image.width; x++) if (dark(x, y)) return true;
        return false;
      };

      const edge = 60;
      const scale = Math.floor((image.width - edge * 2) / count);
      const left = Math.floor((image.width - scale * count) / 2);
      const middle = (at: number) => Math.floor((at + 0.5) * scale);
      const bottom = edge + scale * count;
      return {
        squares: Array.from({ length: count }, (_, y) =>
          Array.from({ length: count }, (_, x) => dark(left + middle(x), edge + middle(y))),
        ),
        nameUnder: anyDark(bottom, image.height),
        edgeAbove: anyDark(0, edge),
        opaque: data[3] === 255,
      };
    },
    { base64: png.toString("base64"), count },
  );

test("somebody's code leads another person to a conversation with them", async ({
  page,
  browser,
  baseURL,
}) => {
  // Two people, a picture read back and three looks for barriers.
  test.slow();
  await elsewhere(page);
  await page.goto("/");
  const menu = page.locator("[data-user-menu]");
  const dialog = page.getByRole("dialog");
  const open = async () => {
    await menu.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("menuitem", { name: "My code" }).click();
    await expect(dialog).toBeFocused();
  };
  await open();

  const link = `https://${ADDRESS}/u/founder`;
  await expect(dialog.getByText(link)).toBeVisible();
  for (const control of await dialog.getByRole("button").all())
    expect((await control.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  expect(await violations(page)).toEqual([]);

  const shown = await squaresShown(dialog.getByRole("img", { name: /^Code for/ }));
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    dialog.getByRole("button", { name: "Save picture" }).click(),
  ]);
  expect(download.suggestedFilename()).toBe("founder.png");
  const saved = await squaresSaved(page, readFileSync(await download.path()), shown.length);
  expect(saved.squares).toEqual(shown);
  expect(saved).toMatchObject({ nameUnder: true, edgeAbove: false, opaque: true });

  // The keyboard goes back to where it was, the second time as the first.
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(menu).toBeFocused();
  await open();
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();

  const other = await pageOf(browser, baseURL!, "neighbour");
  try {
    await other.goto(new URL(link).pathname);
    await expect(other.getByRole("heading", { name: "founder" })).toBeVisible();
    await expect(other.getByRole("button", { name: "My code" })).toHaveCount(0);
    expect(await violations(other)).toEqual([]);
    // To the person whose page this is, and nobody else.
    const { id } = await (await page.request.get("/api/me", { headers: asFounder() })).json();
    const [sent] = await Promise.all([
      other.waitForRequest((each) => each.url().endsWith("/api/direct")),
      other.getByRole("button", { name: "Message" }).click(),
    ]);
    expect(sent.postDataJSON()).toMatchObject({ userIds: [id] });
    await expect(other).toHaveURL(/\/rooms\/[0-9a-f-]+$/);
    await expect(other.getByRole("heading", { name: "founder" }).first()).toBeVisible();

    await other.goto("/u/never-used");
    await expect(other.getByRole("alert")).toContainText("Nobody was found here.");
    await expect(other.getByRole("button", { name: "Message" })).toHaveCount(0);
  } finally {
    await other.context().close();
  }
});

test("your own page has your code instead of Message", async ({ page }) => {
  await elsewhere(page);
  // The longest name there can be, in one word, on a phone.
  await page.setViewportSize({ width: 360, height: 740 });
  await page.route("**/api/people/founder", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ json: { ...(await response.json()), displayName: "W".repeat(64) } });
  });
  await page.goto("/u/founder");
  await expect(page.getByRole("heading", { name: "WWW" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  await expect(page.getByRole("button", { name: "Message" })).toHaveCount(0);
  await page.getByRole("button", { name: "My code" }).click();
  await expect(page.getByRole("dialog").getByText(`https://${ADDRESS}/u/founder`)).toBeVisible();
});

test("somebody who cannot be messaged is refused in the usual words", async ({
  browser,
  baseURL,
  request,
}) => {
  const neighbour = await sessionOf(baseURL!, "neighbour");
  const outsider = await sessionOf(baseURL!, "outsider");
  const { id } = await (await request.get("/api/me", { headers: neighbour.headers })).json();
  const { headers } = outsider;
  expect((await request.post("/api/me/blocks", { headers, data: { user: id } })).ok()).toBe(true);
  const page = await pageOf(browser, baseURL!, "neighbour");
  try {
    await page.goto("/u/outsider");
    await page.getByRole("button", { name: "Message" }).click();
    await expect(page.getByRole("alert")).toHaveText("That conversation cannot be opened.");
    await expect(page).toHaveURL(/\/u\/outsider$/);
  } finally {
    await request.delete(`/api/me/blocks/${id}`, { headers });
    await page.context().close();
  }
});

test.describe("signed out", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("the page is the same whether or not there is such a person", async ({ page, request }) => {
    const server = await (await request.get("/api/server", { headers: asFounder() })).json();
    const asked: string[] = [];
    page.on("request", (each) => {
      if (each.url().includes("/api/people")) asked.push(each.url());
    });

    const pages: { title: string; text: string; served: string }[] = [];
    for (const name of ["founder", "never-used"]) {
      const response = await page.goto(`/u/${name}`);
      await expect(
        page.getByRole("heading", { name: server.branding?.name || server.name }),
      ).toBeVisible();
      await expect(page.getByRole("link", { name: "Sign in" })).toHaveAttribute(
        "href",
        `/signin?next=/u/${name}`,
      );
      pages.push({
        title: await page.title(),
        // Without what is shown while Baraza opens, which may be there still.
        text: await page.locator("#__nuxt").innerText(),
        served: await response!.text(),
      });
      expect(await violations(page)).toEqual([]);
    }
    expect(pages[1]).toEqual(pages[0]);
    expect(pages[0]!.text).not.toContain("founder");
    expect(asked).toEqual([]);
  });

  test("signing in leads back to the page, and opens nothing by itself", async ({
    page,
    baseURL,
  }) => {
    await sessionOf(baseURL!, "outsider");
    const opened: string[] = [];
    page.on("request", (each) => {
      if (each.method() === "POST" && each.url().endsWith("/api/direct")) opened.push(each.url());
    });

    await page.goto("/u/founder");
    await page.getByRole("link", { name: "Sign in" }).click();
    await page.getByLabel("Username or email").fill("outsider");
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();

    await expect(page.getByRole("button", { name: "Message" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "founder" })).toBeVisible();
    await expect(page).toHaveURL(/\/u\/founder$/);
    expect(opened).toEqual([]);
  });
});
