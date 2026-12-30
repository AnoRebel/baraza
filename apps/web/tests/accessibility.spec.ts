import { expect, test, type Page } from "@playwright/test";

import { violations } from "./axe.helpers";
import { canFail } from "./crash.helpers";
import { asFounder } from "./stored-session";

/*
 * Whether somebody who cannot see the screen, or cannot use a mouse, can use
 * this at all.
 *
 * Run against a real browser rather than parsed markup, because the questions
 * worth asking need layout: whether a control is visible, what colour it
 * actually resolves to, where the focus ring goes. jsdom answers none of those
 * and would let all three pass while being wrong.
 */

/**
 * Waits until the application has finished taking the page over.
 *
 * Nuxt renders on the client, so for a moment after load the document has no
 * title and the page is a shell. Auditing then reports a missing title that
 * is about to arrive — and hides whatever is actually wrong behind it.
 *
 * Worth saying plainly: that moment is real, and somebody using a screen
 * reader does meet an untitled page briefly on a slow connection. Fixing it
 * properly means rendering the title on the server, which this application
 * deliberately does not do. The check waits, and the gap is known.
 */
async function settled(page: Page) {
  await expect.poll(async () => await page.title(), { timeout: 10_000 }).not.toBe("");
}

test.describe("the pages somebody arrives at", () => {
  test("signing in has no accessibility violations", async ({ page }) => {
    await page.goto("/signin");

    await settled(page);

    expect(await violations(page)).toEqual([]);
  });

  test("the conversation list has no accessibility violations", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("button", { name: /Search/ }).waitFor();
    await settled(page);

    expect(await violations(page)).toEqual([]);
  });

  test("a conversation has no accessibility violations", async ({ page }) => {
    await page.goto("/");
    await page
      .getByRole("link", { name: /General/ })
      .first()
      .click();
    await page.waitForURL(/\/rooms\//);

    await settled(page);

    expect(await violations(page)).toEqual([]);
  });

  /*
   * A message offering choices, which is the newest thing a reader meets and
   * the one most likely to be a div with a click handler.
   *
   * Posted over the API rather than through the interface: the question is
   * whether the buttons are usable, not whether a composer can be driven, and
   * a fixture that failed for the second reason would look like a failure of
   * the first.
   */
  test("a message offering choices has no accessibility violations", async ({ page, request }) => {
    const authorised = asFounder();

    /*
     * A channel of its own rather than "General".
     *
     * Every other spec reads that one, and a fixture posting messages with
     * buttons into it changes what they find — which is how two keyboard
     * tests and a messaging test came to fail in the suite while passing
     * alone.
     */
    const slug = `a11y-choices-${Date.now().toString(36)}`;
    const created = await request.post("/api/rooms", {
      headers: authorised,
      data: { slug, name: slug, topic: "Messages that ask something" },
    });
    expect(created.ok(), "the fixture channel could not be created").toBeTruthy();
    const room = await created.json();

    const posted = await request.post(`/api/rooms/${room.id}/messages`, {
      headers: authorised,
      data: {
        body: `Accessible choices ${Date.now().toString(36)}`,
        actions: [
          { name: "yes", label: "Yes" },
          { name: "no", label: "No" },
          { name: "docs", label: "Read more", capability: "open", url: "https://example.test/x" },
        ],
      },
    });
    expect(posted.ok(), "the fixture message was refused").toBeTruthy();

    await page.goto("/");
    await page
      .getByRole("link", { name: new RegExp(slug, "i") })
      .first()
      .click();
    await page.waitForURL(/\/rooms\//);

    // The buttons are there, and they are buttons: a div with a click handler
    // would not be found by role, which is how a screen reader looks too.
    await expect(page.getByRole("button", { name: "Yes" }).first()).toBeVisible();

    await settled(page);

    expect(await violations(page)).toEqual([]);
  });

  /*
   * A message open for editing, which the audit had never seen.
   *
   * The hint under the box — "Enter to save, Esc to cancel" — is only in the
   * document while an edit is in progress, so every previous run audited a
   * conversation without it. Its silence was not evidence that the hint was
   * readable; it was evidence that nothing had looked.
   */
  test("a message being edited has no accessibility violations", async ({ page }) => {
    const slug = `a11y-edit-${Date.now().toString(36)}`;

    await page.goto("/");
    await page
      .getByRole("button", { name: /new channel/i })
      .first()
      .click();
    await page.getByLabel(/name/i).first().fill(slug);
    await page.getByRole("button", { name: /^create$/i }).click();
    await page.getByRole("textbox", { name: /message/i }).waitFor();

    const body = `to edit ${Date.now().toString(36)}`;
    await page.getByRole("textbox", { name: /message/i }).fill(body);
    await page.keyboard.press("Enter");
    await expect(page.getByText(body, { exact: true })).toBeVisible();

    // The controls appear on the message, so it has to be hovered first.
    await page.getByText(body, { exact: true }).hover();
    await page.locator('button[title="Edit"]').last().click();
    await expect(page.getByRole("textbox", { name: /edit this message/i })).toBeFocused();

    await settled(page);

    expect(await violations(page)).toEqual([]);
  });

  // Each tab, since a hidden panel is not audited.
  for (const tab of ["profile", "security", "appearance", "notifications", "privacy", "more"]) {
    test(`settings (${tab}) has no accessibility violations`, async ({ page }) => {
      await page.goto(`/settings?tab=${tab}`);

      await settled(page);

      expect(await violations(page)).toEqual([]);
    });
  }
});

test("setting up two-step sign-in shows a code to scan, with the key below it", async ({
  page,
  request,
}) => {
  await page.goto("/settings?tab=security");
  await page.getByRole("button", { name: "Set up two-step sign-in" }).click();

  const code = page.getByRole("img", { name: "Code to scan with your authenticator app" });
  await expect(code).toBeVisible();
  // The key, for anybody who cannot scan.
  const key = page.getByText(/^[A-Z2-7]{16,}$/);
  await expect(key).toBeVisible();
  const [picture, text] = [(await code.boundingBox())!, (await key.boundingBox())!];
  expect(picture.width).toBeGreaterThanOrEqual(150);
  expect(picture.height).toBeCloseTo(picture.width, 0);
  expect(text.y).toBeGreaterThanOrEqual(picture.y + picture.height);
  // Squares are drawn, not only the white behind them.
  const squares = (await code.locator("path").boundingBox())!;
  expect(squares.width).toBeGreaterThan(picture.width / 2);
  expect(await violations(page)).toEqual([]);

  // Nothing is turned on until a code from the app is given, and none was.
  await page.getByRole("button", { name: "Cancel setting this up" }).click();
  await expect(page.getByRole("button", { name: "Set up two-step sign-in" })).toBeVisible();
  const status = await request.get("/api/me/second-factor", { headers: asFounder() });
  expect(status.ok(), await status.text()).toBeTruthy();
  expect(await status.json()).toMatchObject({ enrolled: false });
});

test.describe("with many notifications waiting", () => {
  // So that the answer below is the one the page is given, and nothing kept.
  test.use({ serviceWorkers: "block" });

  test("the bell is called what it shows, with more waiting than it counts", async ({ page }) => {
    await page.route("**/api/me/notifications/count", (route) =>
      route.fulfill({ json: { unread: 12 } }),
    );
    await page.goto("/");
    await expect(page.getByRole("button", { name: "Notifications, 9+ unread" })).toHaveText("9+");

    expect(await violations(page)).toEqual([]);
  });
});

test.describe("what stands where something could not be shown", () => {
  // Its answers would not pass through what makes a part of the page fail.
  test.use({ serviceWorkers: "block" });
  test.beforeEach(() => test.slow());

  for (const colorScheme of ["light", "dark"] as const) {
    test(`a page's panel has no accessibility violations (${colorScheme})`, async ({ page }) => {
      await page.emulateMedia({ colorScheme });
      await canFail(page, "settings");
      await page.goto("/settings");
      await page.locator("[data-crash]").getByText("More details").click();
      expect(await violations(page)).toEqual([]);
    });

    test(`the error page has no accessibility violations (${colorScheme})`, async ({ page }) => {
      await page.emulateMedia({ colorScheme });
      await canFail(page, "app");
      await page.goto("/");
      await page.getByText("More details").click();
      expect(await violations(page)).toEqual([]);
    });
  }
});
