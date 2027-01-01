import { expect as expected, type Page, test } from "@playwright/test";

import { violations } from "./axe.helpers";

/*
 * What the interface speaks: what somebody chose, or else their device's
 * language, or else the baraza's.
 */

// Each check loads the application several times over.
const expect = expected.configure({ timeout: 15_000 });
test.describe.configure({ timeout: 90_000 });

// Or the worker answers in place of what these checks change on its way.
test.use({ serviceWorkers: "block" });

const button = (page: Page, name: string) =>
  page
    .getByRole("group", { name: /^(Language|Lugha)$/ })
    .getByRole("button", { name, exact: true });
const pressed = (page: Page, name: string) =>
  expect(button(page, name)).toHaveAttribute("aria-pressed", "true");

/** Every language whose words are asked for. */
function asked(page: Page) {
  const languages: string[] = [];
  page.on("request", (request) => {
    const words = /\/_locales\/index\/(\w+)\//.exec(request.url());
    if (words) languages.push(words[1]!);
  });
  return languages;
}

test.describe("on a device in Swahili", () => {
  test.use({ locale: "sw-TZ" });

  test("starts in Swahili, and in English once that is chosen", async ({
    page,
    context,
    baseURL,
  }) => {
    // What was written for everybody, whether or not they chose.
    await context.addCookies([{ name: "user-locale", value: "en", url: baseURL! }]);
    const languages = asked(page);
    await page.goto("/settings?tab=appearance");
    await expect(page.getByRole("heading", { name: "Mipangilio", exact: true })).toBeVisible();
    expect(languages).toEqual(["sw"]);
    await expect(page.locator("html")).toHaveAttribute("lang", /^sw/);
    await expect(page).toHaveTitle(/Mipangilio/);

    await page.getByRole("tab", { name: "Muonekano" }).click();
    await pressed(page, "Fuata kifaa changu");
    await page.evaluate(() => ((window as { same?: boolean }).same = true));
    const other = await context.newPage();
    await other.goto("/");
    await expect(other.getByRole("link", { name: "Mipangilio" }).first()).toBeVisible();

    await button(page, "English").click();
    await expect(page.getByRole("heading", { name: "Settings", exact: true })).toBeVisible();
    await expect(page).toHaveTitle(/Settings/);
    await expect(page.locator("html")).toHaveAttribute("lang", /^en/);
    // Where they were, and with nothing loaded again.
    await expect(button(page, "English")).toBeFocused();
    await pressed(page, "English");
    expect(await page.evaluate(() => (window as { same?: boolean }).same)).toBe(true);
    await expect(other.getByRole("link", { name: "Settings" }).first()).toBeVisible();

    languages.length = 0;
    await page.reload();
    await expect(page.getByRole("heading", { name: "Settings", exact: true })).toBeVisible();
    expect(languages).toEqual(["en"]);

    await page.getByRole("tab", { name: "Appearance" }).click();
    await button(page, "Follow my device").click();
    await expect(page.getByRole("heading", { name: "Mipangilio", exact: true })).toBeVisible();
  });
});

test("a language whose words do not come is not said to be spoken", async ({ page }) => {
  const words = "**/_locales/index/sw/**";
  const settings = "/settings?tab=appearance";
  await page.route(words, (route) => route.abort());
  await page.goto(settings);
  const refused = page.waitForEvent("requestfailed", (request) => /\/sw\//.test(request.url()));
  await button(page, "Kiswahili").click();
  await refused;
  await pressed(page, "English");
  await page.unroute(words);
  await button(page, "Kiswahili").click();
  await pressed(page, "Kiswahili");
  await expect(page.getByRole("heading", { name: "Mipangilio", exact: true })).toBeVisible();

  // And when somebody follows a link before they do, it goes along.
  await button(page, "English").click();
  await pressed(page, "English");
  await page.reload();
  let come = () => {};
  const held = new Promise<void>((then) => (come = then));
  await page.route(words, async (route) => {
    await held;
    await route.continue();
  });
  const asking = page.waitForRequest(/_locales\/index\/sw\//);
  await button(page, "Kiswahili").click();
  await asking;
  await page.getByRole("link", { name: "Events", exact: true }).first().click();
  await expect(page).toHaveURL(/\/events$/);
  come();
  await expect(page.getByRole("link", { name: "Mipangilio" }).first()).toBeVisible();
  await expect(page).toHaveURL(/\/events$/);

  // Dates as well, which have no Swahili but the browser's.
  await page.getByRole("button", { name: "Mwezi", exact: true }).first().click();
  const month = new Date().toLocaleDateString("sw", { month: "long", year: "numeric" });
  await expect(page.getByRole("heading", { name: month })).toBeVisible();
});

test.describe("before signing in", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("the language is chosen by keyboard, and what was typed stays", async ({ page }) => {
    await page.goto("/signin?next=/people");
    await page.getByLabel("Username or email").fill("asha");
    await pressed(page, "English");
    await expect(page.getByRole("group", { name: "Language" })).toBeVisible();
    await button(page, "Kiswahili").focus();
    await page.keyboard.press("Enter");

    await expect(page.getByRole("group", { name: "Lugha" })).toBeVisible();
    await expect(page).toHaveTitle(/Ingia/);
    await expect(button(page, "Kiswahili")).toBeFocused();
    await expect(page).toHaveURL(/next=/);
    await expect(page.locator("form input").first()).toHaveValue("asha");
    expect(await violations(page)).toEqual([]);

    // What the form says is missing, which it was told before the change.
    await page.keyboard.press("Shift+Tab");
    await page.locator('form button[type="submit"]').click();
    await expect(page.getByText("Andika nenosiri lako hapa.")).toBeVisible();

    await page.reload();
    await pressed(page, "Kiswahili");
  });

  test.describe("where the browser keeps nothing", () => {
    test.use({ locale: "sw-TZ" });

    test("what is shown instead is shown, in the device's language", async ({ page }) => {
      await page.addInitScript(() => {
        Object.defineProperty(window, "localStorage", {
          get: () => {
            throw new DOMException("Blocked", "SecurityError");
          },
        });
      });
      await page.goto("/hakuna/kitu/hapa");
      await expect(page.getByRole("link", { name: "Fungua Baraza upya" })).toBeVisible();
    });
  });

  test.describe("on a device that speaks neither", () => {
    test.use({ locale: "fr-FR" });

    test("the baraza's own language is followed", async ({ page }) => {
      await page.route("**/api/server", async (route) => {
        const response = await route.fetch();
        await route.fulfill({
          response,
          json: { ...(await response.json()), defaultLanguage: "sw" },
        });
      });
      await page.goto("/register");
      await pressed(page, "Kiswahili");
      await expect(page).toHaveURL(/\/register$/);

      // Known the next time, even where the baraza does not answer.
      await page.unroute("**/api/server");
      await page.route("**/api/server", (route) => route.abort());
      const languages = asked(page);
      await page.reload();
      await pressed(page, "Kiswahili");
      expect(languages).toEqual(["sw"]);

      await button(page, "English").click();
      await expect(page.getByRole("group", { name: "Language" })).toBeVisible();
    });
  });
});
