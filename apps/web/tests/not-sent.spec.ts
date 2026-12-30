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

  // Refused again, it is said again.
  const told = page.getByRole("status").filter({ hasText: `Not sent: ${said}` });
  await page.evaluate(() => {
    const said: string[] = [];
    Object.assign(window, { said });
    new MutationObserver((changes) => {
      for (const { target } of changes) said.push(target.textContent ?? "");
    }).observe(document.body, { subtree: true, childList: true, characterData: true });
  });
  await kept.getByRole("button", { name: "Try again" }).click();
  await expect(told).toHaveCount(1);
  await page.evaluate(() => ((window as unknown as { said: string[] }).said.length = 0));
  await kept.getByRole("button", { name: "Try again" }).click();
  await expect
    .poll(() =>
      page.evaluate(
        (said) =>
          (window as unknown as { said: string[] }).said.filter(
            (text) => text === `Not sent: ${said}`,
          ).length,
        said,
      ),
    )
    .toBeGreaterThan(0);

  refusing = false;
  const before = tokens.length;
  await kept.getByRole("button", { name: "Try again" }).click();
  await expect(kept).toHaveCount(0);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
  expect(tokens).toHaveLength(before + 1);
  expect(new Set(tokens).size).toBe(1);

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

test("a refused message goes back to the message box to be changed", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const bad = `a bad word ${Date.now().toString(36)}`;
  const sent: { body: string; attachmentIds: string[] }[] = [];
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    sent.push(route.request().postDataJSON());
    if (!sent.at(-1)!.body.includes(bad)) return route.fallback();
    await route.fulfill({ status: 422, json: { message: "words of the server" } });
  });
  await page
    .locator('input[type="file"]')
    .first()
    .setInputFiles({
      name: "orodha.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("maziwa"),
    });
  const tray = page.locator("[data-uploads]");
  await expect(tray.getByText("orodha.txt")).toBeVisible();
  await expect(tray.getByText(/Full size/i)).toBeVisible();
  await box.fill(bad);
  await box.press("Enter");

  const kept = page.getByRole("group", { name: `Not sent: ${bad}` });
  await expect(kept).toContainText("does not allow some of these words");
  await again(page);
  await box.fill("already here");
  await kept.getByRole("button", { name: "Edit" }).click();
  await expect(kept).toHaveCount(0);
  await expect(box).toHaveValue(`already here\n${bad}`);
  await expect(box).toBeFocused();
  await expect(tray.getByText("orodha.txt")).toBeVisible();

  const good = `a good word ${Date.now().toString(36)}`;
  await box.fill(good);
  await box.press("Enter");
  await expect(page.getByText(good, { exact: true })).toHaveCount(1);
  expect(sent.at(-1)!.attachmentIds).toEqual(sent[0]!.attachmentIds);
  expect(sent[0]!.attachmentIds).toHaveLength(1);
});

test("a message written behind one that waits arrives after it", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const bodies: string[] = [];
  let failing = true;
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    const { body } = route.request().postDataJSON();
    if (failing) return route.fulfill({ status: 503, json: { message: "words of the server" } });
    bodies.push(body);
    await route.fallback();
  });
  const mark = Date.now().toString(36);
  const [first, second] = [`the first of two ${mark}`, `the second of two ${mark}`];
  await box.fill(first);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toBeVisible();
  failing = false;
  await box.fill(second);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toHaveCount(0);
  await expect(page.getByText(second, { exact: true })).toHaveCount(1);
  expect(bodies).toEqual([first, second]);
});

test("what waits goes from another page, once the connection is back", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  let failing = true;
  let arrived = 0;
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    if (failing) return route.abort();
    arrived += 1;
    await route.fallback();
  });
  const said = `from another page ${Date.now().toString(36)}`;
  await box.fill(said);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toBeVisible();
  await page.goto("/settings");
  await expect(page.getByRole("heading").first()).toBeVisible({ timeout: 45_000 });
  failing = false;
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect.poll(() => arrived, { timeout: 20_000 }).toBe(1);
  await expect
    .poll(() => page.evaluate(() => localStorage.getItem("baraza.outbox")))
    .not.toContain(said);
});

test("a message waits for its writer when somebody else has signed in", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const accounts: string[] = [];
  let somebodyElse = true;
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    accounts.push(route.request().postDataJSON().from);
    if (!somebodyElse) return route.fallback();
    // What the server answers for an account that is not the one signed in.
    const from = "00000000-0000-4000-8000-000000000000";
    await route.continue({
      postData: JSON.stringify({ ...route.request().postDataJSON(), from }),
    });
  });
  const said = `for its writer ${Date.now().toString(36)}`;
  await box.fill(said);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toBeVisible();
  await expect(page.getByText("Not sent")).toHaveCount(0);
  somebodyElse = false;
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect(page.getByText("Waiting to send")).toHaveCount(0);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
  const me = await page.evaluate(async () => (await (await fetch("/api/me")).json()).id);
  expect(new Set(accounts)).toEqual(new Set([me]));
});

/** A message that waits and is then being sent, for as long as it is held there. */
async function beingSent(page: Page, room: string, said: string) {
  const tokens: string[] = [];
  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    tokens.push(route.request().postDataJSON().clientToken);
    if (tokens.length === 1) return route.fulfill({ status: 503, json: {} });
    if (tokens.length === 2) await held;
    await route.fallback();
  });
  const box = page.getByRole("textbox", { name: /message/i });
  await box.fill(said);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toBeVisible();
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await expect.poll(() => tokens.length).toBe(2);
  return { tokens, letGo, cross: page.getByRole("button", { name: `Do not send: ${said}` }) };
}

test("words taken back as they arrive are not sent twice", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  const said = `taken back too late ${Date.now().toString(36)}`;
  const { tokens, letGo, cross } = await beingSent(page, room, said);
  await cross.click();
  await expect(box).toHaveValue(said);
  await expect(cross).toHaveCount(0);
  letGo();
  await expect(page.locator("[data-message-id]", { hasText: said })).toHaveCount(1);
  await box.press("Enter");
  await expect(box).toHaveValue("");
  await expect.poll(() => tokens.length).toBe(3);
  expect(new Set(tokens).size).toBe(1);
  await again(page);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
});

test("one being sent is not put into a box with something in it until it is known", async ({
  page,
}) => {
  const { box, room } = await openGeneral(page);
  const said = `on its way already ${Date.now().toString(36)}`;
  const { letGo, cross } = await beingSent(page, room, said);
  await box.fill("already here");
  await cross.click();
  await expect(cross).toHaveAttribute("aria-busy", "true");
  await expect(box).toHaveValue("already here");
  letGo();
  await expect(cross).toHaveCount(0);
  await expect(page.getByText(said, { exact: true })).toHaveCount(1);
  await expect(box).toHaveValue("already here");
});

test("what waits where there is no message box can only be deleted", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    await route.fulfill({ status: 503, json: {} });
  });
  const said = `left behind ${Date.now().toString(36)}`;
  await box.fill(said);
  await box.press("Enter");
  await expect(page.getByText("Waiting to send")).toBeVisible();
  await page.route(`**/api/rooms/${room}`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), member: false } });
  });
  await again(page);
  await expect(page.getByText(said, { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: `Do not send: ${said}` })).toHaveCount(0);
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(page.getByText(said, { exact: true })).toHaveCount(0);
});

test("a message that was only a file, which is gone, can only be deleted", async ({ page }) => {
  const { box, room } = await openGeneral(page);
  await page.route(`**/api/rooms/${room}/messages`, async (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    await route.fulfill({ status: 404, json: { message: "words of the server" } });
  });
  await page
    .locator('input[type="file"]')
    .first()
    .setInputFiles({ name: "ratiba.txt", mimeType: "text/plain", buffer: Buffer.from("saa") });
  await expect(page.locator("[data-uploads]").getByText(/Full size/i)).toBeVisible();
  await box.press("Enter");
  const kept = page.getByRole("group", { name: "Not sent: ratiba.txt" });
  await expect(kept).toContainText("An attached file is no longer there: ratiba.txt");
  await expect(kept.getByRole("button")).toHaveText(["Delete"]);
  await kept.getByRole("button").click();
  await expect(kept).toHaveCount(0);
});
