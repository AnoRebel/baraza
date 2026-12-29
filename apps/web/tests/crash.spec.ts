import { type APIRequestContext, expect as usual, type Page, test } from "@playwright/test";

import { canFail, failNow, notFetched } from "./crash.helpers";
import { asFounder } from "./stored-session";

/*
 * One part failing does not take the rest with it.
 *
 * On the built application, where Vue names the kinds of error by number only.
 * What fails is asked to from outside: see crash.helpers.ts.
 */

// Every file is changed on its way, so a page takes its time.
const expect = usual.configure({ timeout: 15_000 });
test.slow();
// Its answers would not pass through the check.
test.use({ serviceWorkers: "block" });

const run = Date.now().toString(36);
let made = 0;

/** A channel of its own with these messages in it. */
async function channelWith(request: APIRequestContext, ...bodies: string[]) {
  const headers = asFounder();
  const name = `crash-${run}-${made++}`;
  const room = await request.post("/api/rooms", { headers, data: { slug: name, name } });
  expect(room.ok()).toBeTruthy();
  const { id } = (await room.json()) as { id: string };
  const sent: string[] = [];
  for (const body of bodies) {
    const message = await request.post(`/api/rooms/${id}/messages`, { headers, data: { body } });
    expect(message.ok()).toBeTruthy();
    sent.push(((await message.json()) as { id: string }).id);
  }
  return { id, name, sent };
}

const panel = (page: Page) => page.locator("[data-crash]");
const box = (page: Page) => page.getByRole("textbox", { name: /message/i });
const sidebar = (page: Page) => page.locator("aside[data-chrome]");
/** Says whether the page has been opened anew since. */
const mark = (page: Page) => page.evaluate(() => void ((window as { same?: true }).same = true));
const isSame = (page: Page) => page.evaluate(() => (window as { same?: true }).same === true);

test("a message that cannot be drawn leaves a line, and the rest of the conversation", async ({
  page,
  request,
}) => {
  const { id, sent } = await channelWith(request, "Habari za asubuhi", "Nzuri sana", "Karibuni");
  // Buttons where there are none: drawing them is what fails.
  await page.route(`**/api/rooms/${id}/messages*`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const text = (await response.text()).replace(
      `"body":"Nzuri sana"`,
      `"body":"Nzuri sana","actions":[null]`,
    );
    await route.fulfill({ response, body: text });
  });
  await page.goto(`/rooms/${id}`);

  const line = page.locator(`[data-message-id="${sent[1]}"]`);
  await expect(line).toHaveText("This message could not be shown.");
  await expect(page.getByText("Habari za asubuhi")).toBeVisible();
  await expect(page.getByText("Karibuni", { exact: true })).toBeVisible();
  await expect(panel(page)).toHaveCount(0);

  await box(page).fill("Bado naweza kuandika");
  await box(page).press("Enter");
  await expect(page.locator("[data-message-id]", { hasText: "Bado naweza" })).toBeVisible();
  await expect(line).toBeVisible();
});

test("a sidebar that cannot be drawn leaves the page, and comes back", async ({
  page,
  request,
}) => {
  const { id, name } = await channelWith(request);
  await canFail(page, "AppSidebar");
  await page.goto(`/rooms/${id}`);

  await expect(panel(page)).toContainText("The rest of Baraza still works.");
  await box(page).fill("Hapa pako sawa");
  await failNow(page);
  await panel(page).getByRole("button", { name: "Try again" }).click();
  await expect(sidebar(page).getByRole("link", { name })).toBeVisible();
  await expect(panel(page)).toHaveCount(0);
  await expect(box(page)).toHaveValue("Hapa pako sawa");
});

test("a thread that cannot be drawn can be closed, and the draft beside it stays", async ({
  page,
  request,
}) => {
  const { id, sent } = await channelWith(request, "Swali");
  await canFail(page, "ThreadPanel");
  await page.goto(`/rooms/${id}`);
  await box(page).fill("Nusu ya sentensi");

  const row = page.locator(`[data-message-id="${sent[0]}"]`);
  await row.hover();
  await row.getByRole("button", { name: "Reply in thread" }).click();
  await expect(panel(page)).toContainText("Something went wrong here");
  await panel(page).getByRole("button", { name: "Try again" }).click();
  await expect(panel(page)).toHaveCount(1);
  await panel(page).getByRole("button", { name: "Close" }).click();
  await expect(panel(page)).toHaveCount(0);
  await expect(box(page)).toHaveValue("Nusu ya sentensi");

  await failNow(page);
  await row.hover();
  await row.getByRole("button", { name: "Reply in thread" }).click();
  await expect(page.getByRole("complementary", { name: "Thread" })).toBeVisible();
});

test("a dialog that cannot be drawn closes and says so, and opens the next time", async ({
  page,
}) => {
  await canFail(page, "SearchPalette");
  await page.goto("/");
  await sidebar(page).waitFor();
  await page.keyboard.press("ControlOrMeta+k");
  await expect(page.getByText("That could not be opened. Try again.")).toBeVisible();
  await expect(panel(page)).toHaveCount(0);
  await failNow(page);
  await page.keyboard.press("ControlOrMeta+k");
  await expect(page.getByRole("dialog").getByRole("textbox")).toBeVisible();
});

test("a page that cannot be drawn leaves the sidebar, and another page clears it", async ({
  page,
  request,
}) => {
  const { id, name } = await channelWith(request, "Salamu");
  await canFail(page);
  await page.goto(`/rooms/${id}`);
  await mark(page);
  await box(page).fill("Nitarudi kumalizia");
  await failNow(page, "settings", "ChatRoom");

  const settings = sidebar(page).locator('a[href="/settings"]').first();
  await settings.click();
  await expect(panel(page)).toContainText("Something went wrong here");
  await expect(panel(page).getByRole("alert")).toHaveCount(1);
  // The sidebar knows where this is, though the page never came.
  await expect(sidebar(page).getByRole("link", { name })).not.toHaveAttribute("aria-current");
  const details = panel(page).getByText("More details");
  await details.click();
  await expect(panel(page)).toContainText("Error: settings was asked to fail");

  // To a page that is well, and one that is not, and that one mended.
  await sidebar(page).getByRole("link", { name: "Projects" }).click();
  await expect(panel(page)).toHaveCount(0);
  await expect(page.getByRole("main").getByRole("heading").first()).toBeVisible();
  await sidebar(page).getByRole("link", { name }).click();
  await expect(panel(page)).toBeVisible();
  await failNow(page);
  const again = panel(page).getByRole("button", { name: "Try again" });
  await again.focus();
  await again.press("Enter");
  await expect(box(page)).toHaveValue("Nitarudi kumalizia");
  expect(await page.evaluate(() => document.activeElement !== document.body)).toBe(true);
  expect(await isSame(page), "the page was not opened anew").toBe(true);
});

test("the first page failing still opens the rest", async ({ page }) => {
  await canFail(page, "settings");
  await page.goto("/settings");
  await expect(panel(page)).toBeVisible();
  await expect(sidebar(page)).toBeVisible();
  await expect(page.locator("#splash")).toHaveCount(0);
});

test("on a phone the sidebar can be opened from beside a page that failed", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 720 });
  await canFail(page, "settings");
  await page.goto("/settings");
  await panel(page).getByRole("button", { name: "Channels" }).click();
  await sidebar(page).getByRole("link", { name: "Projects" }).click();
  await expect(panel(page)).toHaveCount(0);
  await expect(page.getByRole("main").getByRole("heading").first()).toBeInViewport();
});

test("a panel whose file cannot be fetched says so, and can be had again", async ({
  page,
  request,
}) => {
  const { id } = await channelWith(request, "Salamu");
  let offline = true;
  await notFetched(page, "FilesPanel", () => offline);
  await page.goto(`/rooms/${id}`);
  await box(page).fill("Nusu");
  await page.getByRole("button", { name: "Media and files" }).click();
  await expect(panel(page)).toContainText("Check your connection");
  await expect(box(page)).toHaveValue("Nusu");

  // Some engines keep the refusal for as long as the page is open.
  offline = false;
  await panel(page).getByRole("button", { name: "Try again" }).click();
  const files = page.getByRole("complementary", { name: "Media and files" });
  const reload = panel(page).getByRole("button", { name: "Reload" });
  await expect(files.or(reload)).toBeVisible();
  if (await reload.isVisible()) {
    await reload.click();
    await page.getByRole("button", { name: "Media and files" }).click();
  }
  await expect(files).toBeVisible();
  await expect(box(page)).toHaveValue("Nusu");
});

test("a list of channels that cannot be read costs the sidebar and nothing else", async ({
  page,
  request,
}) => {
  const { id, name } = await channelWith(request, "Salamu");
  let bad = true;
  await page.route("**/api/rooms", async (route) => {
    if (!bad || route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    await route.fulfill({ response, json: [null, ...((await response.json()) as unknown[])] });
  });
  await page.goto(`/rooms/${id}`);
  await expect(page.getByText("Salamu")).toBeVisible();
  await expect(panel(page)).toContainText("The rest of Baraza still works.");
  bad = false;
  await panel(page).getByRole("button", { name: "Try again" }).click();
  await expect(sidebar(page).getByRole("link", { name })).toBeVisible();
});

test("a small part of a thread that cannot be fetched leaves the thread", async ({
  page,
  request,
}) => {
  const { id, sent } = await channelWith(request, "Swali");
  await notFetched(page, "UnsentReplies");
  await page.goto(`/rooms/${id}`);
  const row = page.locator(`[data-message-id="${sent[0]}"]`);
  await row.hover();
  await row.getByRole("button", { name: "Reply in thread" }).click();
  const thread = page.getByRole("complementary", { name: "Thread" });
  await expect(page.getByText("This part could not be loaded.").first()).toBeVisible();
  await expect(thread.getByRole("textbox")).toBeVisible();
  await expect(panel(page)).toHaveCount(0);
});

test("a call link says when calls could not be loaded, and has them tried again", async ({
  page,
}) => {
  await page.route("**/api/server", async (route) => {
    const response = await route.fetch();
    const info = (await response.json()) as { capabilities: string[] };
    const capabilities = [...new Set([...info.capabilities, "calls"])];
    await route.fulfill({ response, json: { ...info, capabilities } });
  });
  let offline = true;
  await notFetched(page, "CallHost", () => offline);
  await page.goto("/call/haipo");
  await expect(panel(page)).toContainText("Check your connection");
  await expect(page.getByRole("main").getByRole("heading").first()).toBeVisible();
  // It may be over what somebody came for, so it can be put away.
  await panel(page).getByRole("button", { name: "Close" }).click();
  await expect(panel(page)).toHaveCount(0);
  await page.reload();
  await expect(panel(page)).toContainText("Check your connection");
  offline = false;
  await panel(page).getByRole("button", { name: "Try again" }).click();
  // Some engines keep the refusal for as long as the page is open.
  const reload = panel(page).getByRole("button", { name: "Reload" });
  await expect.poll(async () => !(await panel(page).count()) || reload.isVisible()).toBe(true);
  if (await reload.isVisible()) await reload.click();
  await expect(page.getByRole("main").getByRole("heading").first()).toBeVisible();
  await expect(panel(page)).toHaveCount(0);
});

test.describe("signed out", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("what guards the word of a new version is not missed", async ({ page }) => {
    const lost: string[] = [];
    page.on("requestfailed", (request) => void lost.push(request.url()));
    await notFetched(page, "CrashGuard");
    await page.goto("/signin");
    await expect.poll(() => lost.length).toBeGreaterThan(0);
    await page.waitForLoadState("networkidle");
    await expect(page.locator('input[type="password"]')).toBeVisible();
    await expect(page.getByText("Something went wrong here")).toHaveCount(0);
  });
});

test("an error in a click leaves what is on the screen", async ({ page, request }) => {
  const { id } = await channelWith(request, "Salamu");
  const said: string[] = [];
  page.on("console", (message) => void said.push(message.text()));
  await page.goto(`/rooms/${id}`);
  const files = page.getByRole("button", { name: "Media and files" });
  // The listener Vue itself keeps on the button, so the error goes its way.
  await files.evaluate((button) => {
    const kept = Object.getOwnPropertySymbols(button)
      .map((key) => (button as unknown as Record<symbol, unknown>)[key])
      .find((each) => (each as { onClick?: unknown } | undefined)?.onClick);
    (kept as { onClick: { value: () => void } }).onClick.value = () => {
      throw new Error("clicking failed");
    };
  });
  await files.click();
  // Firefox says only what kind of error it was.
  await expect.poll(() => said.join("\n")).toMatch(/clicking failed|^Error$/m);
  await expect(panel(page)).toHaveCount(0);
  await expect(page.getByText("Salamu")).toBeVisible();
});

test("Baraza itself failing has a page of its own, in both languages", async ({
  page,
  baseURL,
}) => {
  // Its words come with it, since the others may be what is missing.
  await page.route("**/_locales/**", (route) => route.abort());
  await canFail(page, "app");
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Something went wrong here" })).toBeVisible();
  await page.context().addCookies([{ name: "user-locale", value: "sw", url: baseURL! }]);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Kuna hitilafu hapa" })).toBeVisible();
  await expect(page.locator("#splash")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Fungua Baraza upya" })).toHaveAttribute("href", "/");
});

test("an address that leads nowhere says so", async ({ page }) => {
  await page.goto("/hakuna/kitu/hapa");
  await expect(
    page.getByRole("heading", { name: "There is nothing at this address" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Open Baraza again" }).click();
  await expect(sidebar(page)).toBeVisible();
});
