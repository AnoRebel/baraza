import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";

/*
 * The top of a conversation on a phone.
 *
 * Everything this person may do is offered at once here — calls on, and every
 * power the founder has — since it is all of it together that has to leave
 * room for the name.
 */

const password = "correct horse battery staple";
const other = "mwanaidi-makame";
const translate = "Translate this conversation automatically";

interface Conversation {
  id: string;
  name: string;
}
const conversations: Record<string, Conversation> = {};

test.beforeAll(async ({ playwright, baseURL }) => {
  const outside = await playwright.request.newContext({ baseURL: baseURL! });
  const signIn = (username: string) =>
    outside.post("/api/auth/signin", { data: { username, password } });
  // Registered only when there is nobody yet: an address has five an hour.
  if (!(await signIn(other)).ok()) {
    await outside.post("/api/auth/register", { data: { username: other, password } });
  }
  const headers = { Authorization: `Bearer ${(await (await signIn("founder")).json()).token}` };
  const send = async (method: "post" | "put", path: string, data?: unknown) => {
    const response = await outside[method](path, { headers, data });
    expect(response.ok(), `${path}: ${await response.text()}`).toBeTruthy();
    return (await response.text()) ? response.json() : undefined;
  };
  await send("put", "/api/admin/features/calls", { enabled: true });
  const slug = `header-${Date.now().toString(36)}`;
  const name = "Mabadiliko ya tabianchi Afrika Mashariki";
  const channel = await send("post", "/api/rooms", { slug, name, topic: "What we are reading" });
  conversations.channel = { id: channel.id, name };
  const direct = await send("post", "/api/direct", { usernames: [other] });
  conversations["direct conversation"] = { id: direct.id, name: other };
  await outside.dispose();
});

const header = (page: Page) => page.locator("section > header").first();
const more = (page: Page) => page.locator("[data-conversation-menu]");
const panel = (page: Page) => page.getByRole("complementary", { name: "Media and files" });

async function visit(page: Page, { id }: Conversation) {
  // As on a server that translates for everybody, whichever browser this is.
  await page.route("**/api/me/translation", async (route) => {
    const response = await route.fetch();
    const overview = await response.json();
    const providers = overview.providers.map((one: { name: string }) =>
      one.name === "libretranslate" ? { ...one, allowed: true, shared: true } : one,
    );
    await route.fulfill({ response, json: { ...overview, providers, rooms: [] } });
  });
  await page.route("**/api/me/translation/rooms/*", (route) => route.fulfill({ status: 204 }));
  await page.goto(`/rooms/${id}`);
  await page.getByRole("textbox", { name: /message/i }).waitFor();
  await expect(header(page).getByRole("button", { name: "Start a call" })).toBeVisible();
}

/** How many characters of the name are drawn before it is cut short. */
function shownOf(page: Page) {
  return header(page)
    .locator("h1 span")
    .first()
    .evaluate((element) => {
      const text = element.firstChild as Text;
      const whole = element.scrollWidth <= element.clientWidth;
      if (whole) return text.length;
      const canvas = document.createElement("canvas").getContext("2d")!;
      canvas.font = getComputedStyle(element).font;
      const limit = element.getBoundingClientRect().right - canvas.measureText("…").width;
      const range = document.createRange();
      let shown = 0;
      while (shown < text.length) {
        range.setStart(text, 0);
        range.setEnd(text, shown + 1);
        if (range.getBoundingClientRect().right > limit) break;
        shown += 1;
      }
      return shown;
    });
}

for (const width of [360, 390]) {
  for (const kind of ["channel", "direct conversation"]) {
    test.describe(`${width} px wide, a ${kind}`, () => {
      test.use({ viewport: { width, height: 740 }, hasTouch: true, isMobile: true });

      test("has its name, the calls and the menu, and nothing cut off", async ({ page }) => {
        const conversation = conversations[kind]!;
        // Messages that go by themselves are said at the top as well.
        await page.route(`**/api/rooms/${conversation.id}`, async (route) => {
          const response = await route.fetch();
          const room = await response.json();
          await route.fulfill({ response, json: { ...room, retentionSeconds: 7 * 86400 } });
        });
        await visit(page, conversation);
        await expect(page.getByText(/7 days/)).toBeInViewport({ ratio: 1 });
        await expect(header(page).getByRole("heading")).toContainText(conversation.name);
        expect(await shownOf(page)).toBeGreaterThanOrEqual(12);

        const buttons = await header(page)
          .getByRole("button")
          .evaluateAll((all) =>
            all.map((one) => {
              const { left, right } = one.getBoundingClientRect();
              return { name: one.getAttribute("aria-label"), left, right };
            }),
          );
        expect(buttons.map(({ name }) => name)).toEqual([
          "Channels",
          "Start a call",
          "Start a video call",
          `Options for ${conversation.name}`,
        ]);
        for (const { name, left, right } of buttons) {
          expect(left, name!).toBeGreaterThanOrEqual(0);
          expect(right, name!).toBeLessThanOrEqual(width);
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      });

      test("keeps the rest in the menu, and gives the keyboard back", async ({ page }) => {
        await visit(page, conversations[kind]!);
        await more(page).click();
        const menu = page.getByRole("menu");
        await expect(menu.getByRole("menuitem", { name: "Pin to the top" })).toBeAttached();
        await expect(menu.getByRole("menuitemcheckbox", { name: translate })).toBeVisible();
        const bans = menu.getByRole("menuitemcheckbox", { name: "Show who is banned" });
        await expect(bans).not.toBeChecked();
        await page.waitForTimeout(300);
        const found = await new AxeBuilder({ page })
          .include('[role="menu"]')
          .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
          .analyze();
        expect(found.violations.map(({ id }) => id)).toEqual([]);

        await page.keyboard.press("Escape");
        await expect(menu).toHaveCount(0);
        await expect(more(page)).toBeFocused();

        // By keyboard to the end, which has to be in sight to be chosen.
        await page.keyboard.press("Enter");
        await page.keyboard.press("End");
        await expect(menu.locator("button").last()).toBeInViewport({ ratio: 1 });
        await page.keyboard.press("Home");
        await expect(menu.locator("button").first()).toBeInViewport({ ratio: 1 });
        await page.keyboard.press("Enter");
        await expect(panel(page)).toBeFocused();
        await page.keyboard.press("Escape");
        await expect(panel(page)).toHaveCount(0);
        await expect(more(page)).toBeFocused();

        await more(page).click();
        await bans.click();
        await more(page).click();
        await expect(bans).toBeChecked();
      });
    });
  }
}

test.describe("on a phone", () => {
  test.use({ viewport: { width: 360, height: 740 }, hasTouch: true, isMobile: true });

  test("the menu opens the channel's settings, and says that translating is on", async ({
    page,
  }) => {
    await visit(page, conversations.channel!);

    await more(page).click();
    await page.getByRole("menuitem", { name: "Channel settings" }).click();
    const settings = page.getByRole("dialog", { name: /^Settings for/ });
    await settings.getByRole("textbox", { name: "Name" }).focus();
    await page.keyboard.press("Escape");
    await expect(settings).toHaveCount(0);
    await expect(more(page)).toBeFocused();

    const translating = page.getByRole("menuitemcheckbox", { name: translate });
    await more(page).click();
    await expect(translating).not.toBeChecked();
    await translating.click();
    await more(page).click();
    await expect(translating).toBeChecked();
  });
});

test("a wide screen keeps every button at the top", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await visit(page, conversations.channel!);
  for (const name of ["Media and files", translate, "Channel settings", "Show who is banned"]) {
    await expect(header(page).getByRole("button", { name, exact: true })).toBeVisible();
  }
  await more(page).click();
  await expect(page.getByRole("menuitem", { name: "Media and files" })).toHaveCount(0);
});
