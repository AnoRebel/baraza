import { expect, type Page, test } from "@playwright/test";

/*
 * A message that did not go stays in the conversation, says so, and goes only
 * when somebody asks: once, or not at all.
 */

async function openGeneral(page: Page) {
  await page.goto("/");
  await page
    .getByRole("link", { name: /General/i })
    .first()
    .click();
  const box = page.getByRole("textbox", { name: /message/i });
  await box.waitFor();
  return { box, room: page.url().match(/rooms\/([0-9a-f-]+)/)![1]! };
}

/** Loaded again, with the conversation there to look at. */
async function again(page: Page) {
  await page.reload();
  await expect(page.locator('[aria-busy="false"]').first()).toBeVisible({ timeout: 45_000 });
}

test("a refused message is marked, and sent once when tried again", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const tokens: string[] = [];
  let refusing = true;
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    tokens.push(route.request().postDataJSON().clientToken);
    if (!refusing) return route.fallback();
    await route.fulfill({ status: 403, json: { message: "words of the server" } });
  });

  const said = `refused at first ${Date.now().toString(36)}`;
  await box.fill(said);
  await box.press("Enter");

  // In the conversation, and nowhere else: not in the box as well.
  const kept = page.getByRole("group", { name: `Not sent: ${said}` });
  await expect(kept).toBeVisible();
  await expect(kept).toContainText("You can't write here now.");
  await expect(page.getByText("words of the server")).toHaveCount(0);
  await expect(box).toHaveValue("");
  await expect(page.getByRole("status").filter({ hasText: `Not sent: ${said}` })).toHaveCount(1);

  // It is still there the next time, and nothing sent it meanwhile.
  await again(page);
  await expect(kept).toBeVisible();
  expect(tokens).toHaveLength(1);

  refusing = false;
  await kept.getByRole("button", { name: "Try again" }).click();
  await expect(kept).toHaveCount(0);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
  expect(tokens).toHaveLength(2);
  expect(tokens[1]).toBe(tokens[0]);

  await again(page);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
});

test("a refused message holds up nothing, and is gone once deleted", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const refused = `never to be sent ${Date.now().toString(36)}`;
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (!route.request().postData()?.includes(refused)) return route.fallback();
    await route.fulfill({ status: 422, json: { message: "words of the server" } });
  });
  await box.fill(refused);
  await box.press("Enter");
  const kept = page.getByRole("group", { name: `Not sent: ${refused}` });
  await expect(kept).toBeVisible();

  const next = `the one after it ${Date.now().toString(36)}`;
  await box.fill(next);
  await box.press("Enter");
  await expect(page.getByText(next, { exact: true })).toHaveCount(1);
  await expect(kept).toBeVisible();

  await kept.getByRole("button", { name: "Delete" }).click();
  await expect(kept).toHaveCount(0);
  await again(page);
  await expect(page.getByText(next, { exact: true })).toHaveCount(1);
  await expect(page.getByText(refused)).toHaveCount(0);
});

test("one cut off on its way to another baraza is not sent again by itself", async ({ page }) => {
  const { room } = await openGeneral(page);
  let tries = 0;
  await page.route(`**/api/rooms/${room}`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), homeServer: "pale.example" },
    });
  });
  await page.route(`**/api/rooms/${room}/remote/messages`, async (route) => {
    tries += 1;
    if (tries === 1) return route.abort();
    await route.fulfill({ status: 201, json: { id: "$there", sequence: 1 } });
  });
  await again(page);
  const box = page.getByRole("textbox", { name: /message/i });
  const said = `to another baraza ${Date.now().toString(36)}`;
  await box.fill(said);
  await box.press("Enter");

  const kept = page.getByRole("group", { name: `May not have been sent: ${said}` });
  await expect(kept).toContainText("Check the conversation");
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await again(page);
  await expect(kept).toBeVisible();
  expect(tries).toBe(1);

  await kept.getByRole("button", { name: "Try again" }).click();
  await expect(kept).toHaveCount(0);
  expect(tries).toBe(2);
});
