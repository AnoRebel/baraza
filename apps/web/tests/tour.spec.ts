import { expect, test, type Page } from "@playwright/test";

import { SESSION } from "../playwright.config";
import { violations } from "./axe.helpers";
import { SEEN } from "./introductions";
import { asFounder } from "./stored-session";

/*
 * The introduction somebody meets on their first arrival, and leaving it.
 *
 * This has its own account, registered as the test runs. Whether the tour
 * appears is a property of the account rather than the browser — the record is
 * users.tour_progress on the server — so a shared account sees it exactly once
 * ever, and an assertion made against one is an assertion that stops running
 * the moment somebody else's test gets there first.
 *
 * A fresh account each run is what keeps this checking something. It is also
 * why the tour is not dismissed here through storage: somebody who cannot use
 * a mouse has to be able to leave, and that is the thing worth asserting.
 */

// Unique per run, because the account outlives the test.
const username = `tourist${Date.now().toString(36)}`;
const password = "correct horse battery staple";

test.use({ storageState: { cookies: [], origins: [] } });

test("the introduction can be left from the keyboard", async ({ page }) => {
  await page.goto("/register");
  await page.getByRole("button", { name: /create account/i }).waitFor();

  await page.getByLabel(/^username/i).fill(username);
  await page.getByLabel(/^password/i).fill(password);
  await page.getByRole("button", { name: /create account/i }).click();

  await page.waitForURL((url) => !url.pathname.startsWith("/register"));

  /*
   * It is shown on arrival rather than on request, so a first visit explains
   * itself. An account that never sees it has lost the explanation.
   */
  const tour = page.locator(".driver-popover");
  await expect(tour).toBeVisible({ timeout: 10000 });

  await page.keyboard.press("Escape");
  await expect(tour).toHaveCount(0);

  /*
   * And it stays gone. The record is on the account, so a reload is the honest
   * check: a tour that came back on every visit would be the application
   * explaining itself to somebody who has already read it.
   */
  await page.reload();
  await page
    .getByRole("button", { name: /search/i })
    .first()
    .waitFor();
  await expect(tour).toHaveCount(0);
});

/*
The introduction is not given where it has nothing to point at.

The chat tour names four controls, all of them on the conversation screen. The
layout it starts from is shared by settings, administration, reports and the
audit log — and on any of those every selector misses, so driver.js falls back
to an empty div at the centre of the screen. It then marks that div
aria-haspopup, which axe reports as a critical violation, and traps Tab inside
its own two buttons, so somebody navigating by keyboard on their first visit
can reach Next and Close and nothing else.

Neither was visible for a long time, because the suite dismisses the tour
before everything else runs: every other check sees the application as somebody
who has already been through it.
*/
test("the introduction is not given on a page it cannot describe", async ({ page }) => {
  const username = `settler${Date.now().toString(36)}`;
  const password = "correct horse battery staple";

  await page.goto("/register");
  await page.getByRole("button", { name: /create account/i }).waitFor();
  await page.getByLabel(/^username/i).fill(username);
  await page.getByLabel(/^password/i).fill(password);
  await page.getByRole("button", { name: /create account/i }).click();
  await page.waitForURL((url) => !url.pathname.startsWith("/register"));

  /*
   * Straight to settings without dismissing anything.
   *
   * The dismissal is the trap in writing this test: pressing Escape marks the
   * tour seen on the account, and it would then never appear anywhere — so
   * the test would pass with every guard removed. An account that has not
   * seen it, on a page the tour cannot describe, is the only state that
   * actually asks the question.
   */
  await page.goto("/settings");
  await page
    .getByRole("heading", { name: /settings/i })
    .first()
    .waitFor();

  // Long enough that a tour which was going to appear has.
  await page.waitForTimeout(3000);

  const tour = page.locator(".driver-popover");
  await expect(tour, "the chat tour was given on the settings page").toHaveCount(0);

  /*
   * And the empty div driver.js falls back to is not in the document.
   *
   * That element is the whole problem: it carries aria-haspopup on a plain
   * div, which axe reports as critical, and Tab is trapped in the popover
   * beside it.
   */
  await expect(page.locator("#driver-dummy-element")).toHaveCount(0);

  // Tab still goes somewhere, which it would not inside a trap.
  await page.keyboard.press("Tab");
  const focused = await page.evaluate(() => document.activeElement?.tagName ?? "none");
  expect(focused, "Tab reached nothing, which is what a focus trap looks like").not.toBe("none");
});

/*
The introductions after the first: to files, and to codes.

Given to the founder, whose stored session the suite has already, with the
account's record set to what each check starts from and put back afterwards.
*/
test.describe("the later introductions", () => {
  // No service worker, so that the baraza's address given below is what is used.
  test.use({ storageState: SESSION, serviceWorkers: "block" });

  const progress = "/api/me/preferences/tours";
  /** What a version that knew one introduction left behind. */
  const hadTheFirst = { seen: ["chat"], reached: { chat: 3 } };
  let rooms: string[] = [];

  test.beforeAll(async ({ request }) => {
    for (const name of ["tour-one", "tour-two"]) {
      const made = await request.post("/api/rooms", {
        headers: asFounder(),
        data: { slug: `${name}-${Date.now().toString(36)}`, name },
      });
      expect(made.ok(), await made.text()).toBeTruthy();
      rooms.push(((await made.json()) as { id: string }).id);
    }
  });
  test.afterAll(async ({ request }) => {
    await request.put(progress, { headers: asFounder(), data: SEEN });
    for (const room of rooms) await request.delete(`/api/rooms/${room}`, { headers: asFounder() });
    rooms = [];
  });

  const starting = (page: Page, record: object) => page.request.put(progress, { data: record });
  const popover = (page: Page) => page.locator(".driver-popover");
  const title = (page: Page) => page.locator(".driver-popover-title");
  const pointedAt = (page: Page) => page.locator(".driver-active-element");
  const next = (page: Page) => popover(page).getByRole("button", { name: /^(Next|Done)$/ });
  const loaded = (page: Page) => page.locator("[data-tour~='options']").waitFor();

  /** Keeps the record from arriving until told, to begin something meanwhile. */
  async function holdingTheRecord(page: Page) {
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(`**${progress}`, async (route) => {
      await held;
      await route.continue();
    });
    return release;
  }

  /** Long enough that an introduction which was going to appear has. */
  async function neverAppears(page: Page) {
    await page.waitForTimeout(2500);
    await expect(popover(page)).toHaveCount(0);
  }

  test("comes to somebody who had the first before, and once", async ({ page }) => {
    await starting(page, hadTheFirst);
    await page.goto("/");
    await neverAppears(page);

    await page.goto(`/rooms/${rooms[0]}`);
    await expect(title(page)).toHaveText("Media and files");
    await expect(pointedAt(page)).toHaveAccessibleName("Media and files");
    expect(await violations(page, ".driver-popover")).toEqual([]);

    await page.keyboard.press("ArrowRight");
    await expect(title(page)).toHaveText("Downloading photos and media");
    await expect(pointedAt(page)).toHaveAccessibleName(/^Options for/);
    await next(page).click();
    await expect(title(page)).toHaveText("Your files");
    await expect(pointedAt(page)).toHaveAccessibleName("Settings");
    await next(page).click();
    await expect(popover(page)).toHaveCount(0);

    await expect
      .poll(async () => (await (await page.request.get(progress)).json()).seen)
      .toEqual(["chat", "files"]);

    // The one to codes with the next conversation, and then no more. Somebody
    // has a code of their own only where the baraza has an address.
    await page.route("**/api/server", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        json: { ...(await response.json()), canonicalAddress: "chat.example.org" },
      });
    });
    await page.goto(`/rooms/${rooms[1]}`);
    await expect(title(page)).toHaveText("Scan a code");
    await expect(pointedAt(page)).toHaveAccessibleName("Scan a code");
    expect(await violations(page, ".driver-popover")).toEqual([]);
    await next(page).click();
    await expect(title(page)).toHaveText("My code");
    await expect(pointedAt(page)).toHaveAttribute("data-user-menu", "");
    await next(page).click();
    await expect(title(page)).toHaveText("How your chats look");
    await expect(pointedAt(page)).toHaveAccessibleName("Settings");
    await next(page).click();
    await expect(popover(page)).toHaveCount(0);
    await expect
      .poll(async () => (await (await page.request.get(progress)).json()).seen)
      .toEqual(["chat", "files", "codes"]);
    await page.goto(`/rooms/${rooms[0]}`);
    await loaded(page);
    await neverAppears(page);
  });

  test("the one to codes opens the sidebar on a phone, and the scanner when used", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await starting(page, { seen: ["chat", "files"], reached: {} });
    await page.goto("/");
    await expect(title(page)).toHaveText("Scan a code");
    await expect(pointedAt(page)).toBeInViewport();
    await pointedAt(page).click();
    await expect(popover(page)).toHaveCount(0);
    await expect(page.getByRole("dialog", { name: "Scan a code" })).toBeVisible();
  });

  test("can be read with the pointer on its button", async ({ page }) => {
    await starting(page, hadTheFirst);
    await page.goto(`/rooms/${rooms[0]}`);
    await next(page).hover();
    // The palettes whose buttons have the least contrast to spare.
    for (const palette of ["default", "signal"]) {
      await page.evaluate((name) => {
        const root = document.documentElement;
        root.dataset.theme = name;
        root.classList.remove("dark");
        root.classList.add("light");
      }, palette);
      expect(await violations(page, ".driver-popover"), palette).toEqual([]);
    }
  });

  test("does not follow straight on from the first", async ({ page }) => {
    await starting(page, { seen: [], reached: {} });
    await page.goto(`/rooms/${rooms[0]}`);
    await expect(title(page)).toHaveText("Your conversations");
    await page.keyboard.press("Escape");
    await expect(popover(page)).toHaveCount(0);
    await neverAppears(page);

    await page.locator(`nav a[href$="${rooms[1]}"]`).click();
    await expect(title(page)).toHaveText("Media and files");
  });

  test("goes on from where a closed tab left it", async ({ page }) => {
    await starting(page, hadTheFirst);
    await page.goto(`/rooms/${rooms[0]}`);
    await next(page).click();
    await expect(title(page)).toHaveText("Downloading photos and media");
    await expect
      .poll(async () => (await (await page.request.get(progress)).json()).reached.files)
      .toBe(1);
    await page.evaluate(() => localStorage.clear());

    await page.reload();
    await expect(title(page)).toHaveText("Downloading photos and media");
  });

  test("does not interrupt a message, and gives the keyboard back", async ({ page }) => {
    await starting(page, hadTheFirst);
    const release = await holdingTheRecord(page);
    await page.goto(`/rooms/${rooms[0]}`);
    await loaded(page);
    await page.getByRole("textbox", { name: /^Message/ }).fill("Habari");
    release();
    await neverAppears(page);

    await page.locator(`nav a[href$="${rooms[1]}"]`).click();
    await page.waitForURL(`**/rooms/${rooms[1]}`);
    await expect(popover(page)).toBeVisible();
    await next(page).click();
    await expect(title(page)).toHaveText("Downloading photos and media");
    await page.keyboard.press("Escape");
    await expect(popover(page)).toHaveCount(0);
    const focused = await page.evaluate(() => document.activeElement?.tagName);
    expect(focused, "the keyboard was left nowhere").not.toBe("BODY");
  });

  test("does not come over an open panel", async ({ page }) => {
    await starting(page, hadTheFirst);
    const release = await holdingTheRecord(page);
    await page.goto(`/rooms/${rooms[0]}`);
    await page.getByRole("button", { name: "Media and files", exact: true }).click();
    await page.getByRole("complementary", { name: "Media and files" }).waitFor();
    release();
    await neverAppears(page);
  });

  test("makes way for the panel it points at", async ({ page }) => {
    await starting(page, hadTheFirst);
    await page.goto(`/rooms/${rooms[0]}`);
    await expect(title(page)).toHaveText("Media and files");
    await pointedAt(page).click();

    await expect(popover(page)).toHaveCount(0);
    await expect(page.getByRole("complementary", { name: "Media and files" })).toBeFocused();
  });

  test("points at the menu on a phone, and passes over what is put away", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await starting(page, hadTheFirst);
    await page.goto(`/rooms/${rooms[0]}`);
    await expect(title(page)).toHaveText("Media and files");
    await expect(pointedAt(page)).toHaveAccessibleName(/^Options for/);
    await next(page).click();
    await expect(title(page)).toHaveText("Downloading photos and media");
    await expect(popover(page).getByRole("button", { name: "Done" })).toBeVisible();
  });

  test("is shown again from settings, after the first", async ({ page }) => {
    await starting(page, SEEN);
    await page.goto("/settings?tab=more");
    await page.getByRole("button", { name: "Show me around" }).click();
    await expect(title(page)).toHaveText("Your conversations");
    await page.keyboard.press("Escape");
    await expect(popover(page)).toHaveCount(0);

    await page.locator(`nav a[href$="${rooms[0]}"]`).click();
    await expect(title(page)).toHaveText("Media and files");
  });

  test("the first opens the sidebar on a phone, where all of it is", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await starting(page, { seen: [], reached: {} });
    await page.goto("/");
    await expect(title(page)).toHaveText("Your conversations");
    const box = await pointedAt(page).boundingBox();
    expect(box!.x, "pointing at something off the screen").toBeGreaterThanOrEqual(0);

    // One press puts both away, or it would go on pointing at nothing.
    await page.keyboard.press("Escape");
    await expect(popover(page)).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Close the channel list" })).toHaveCount(0);
  });

  test("leaves the keyboard in what the press opened", async ({ page }) => {
    // The files panel once before, so that its code is here already and it
    // opens within the press itself.
    await starting(page, SEEN);
    await page.goto(`/rooms/${rooms[0]}`);
    const files = page.getByRole("button", { name: "Media and files", exact: true });
    const panel = page.getByRole("complementary", { name: "Media and files" });
    await files.click();
    await expect(panel).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(panel).toHaveCount(0);

    // Forgotten without a reload, which would fetch the code again.
    await page.locator("[data-tour='settings']").click();
    await page.getByRole("tab", { name: "More" }).click();
    await page.getByRole("button", { name: "Show me around" }).click();
    await expect(title(page)).toHaveText("Your conversations");

    await next(page).click();
    await next(page).click();
    await expect(title(page)).toHaveText("Starting a channel");
    await pointedAt(page).getByRole("button", { name: "New channel" }).click();
    await expect(popover(page)).toHaveCount(0);
    const name = page.locator("aside[data-panel] input:not([type=checkbox])").first();
    await expect(name).toBeVisible();
    await page.waitForTimeout(500);
    await expect.soft(name, "the press opened a form and lost its field").toBeFocused();
    await page.getByRole("button", { name: "Cancel" }).click();
    await expect(name).toHaveCount(0);

    // The rest of the first, and then the second.
    await page.locator(`nav a[href$="${rooms[1]}"]`).click();
    await expect(title(page)).toHaveText("What you have missed");
    await page.keyboard.press("Escape");
    await expect(popover(page)).toHaveCount(0);
    await page.locator(`nav a[href$="${rooms[0]}"]`).click();
    await expect(title(page)).toHaveText("Media and files");
    await pointedAt(page).click();
    await expect(panel).toBeVisible();
    await page.waitForTimeout(500);
    await expect(panel, "the press opened the files and left them").toBeFocused();
  });

  test("the first comes when a hidden sidebar is brought back", async ({ page }) => {
    await starting(page, { seen: [], reached: {} });
    await page.addInitScript(() => localStorage.setItem("baraza-sidebar-hidden", "true"));
    await page.goto(`/rooms/${rooms[0]}`);
    await loaded(page);
    // Past the time it waits for the sidebar by itself.
    await page.waitForTimeout(11_000);
    await expect(popover(page)).toHaveCount(0);

    await page.getByRole("button", { name: /show.*sidebar/i }).click();
    await expect(title(page)).toHaveText("Your conversations");
    await page.keyboard.press("Escape");
    await neverAppears(page);
  });

  test("a conversation chosen on a phone is not covered again", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await starting(page, { seen: [], reached: {} });
    await page.goto("/");
    await expect(title(page)).toHaveText("Your conversations");
    await pointedAt(page).locator(`a[href$="${rooms[0]}"]`).click();
    await page.waitForURL(`**/rooms/${rooms[0]}`);
    await loaded(page);
    await neverAppears(page);
    await expect(page.locator(`nav a[href$="${rooms[0]}"]`)).not.toBeInViewport();
  });
});
