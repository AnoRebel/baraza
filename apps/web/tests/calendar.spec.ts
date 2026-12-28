import { expect, test, type Page } from "@playwright/test";

/*
 * The calendar, which is fetched when it is first shown: for sending a message
 * later, and for a status that lasts until a time. And what is there instead
 * when it does not come.
 */

// The worker keeps every built file, so with it none would ever be missing.
test.use({ serviceWorkers: "block" });

const BUILT = "**/_nuxt/**";

/** Chooses the 15th of next month, which is always ahead. */
async function chooseADay(page: Page) {
  const calendar = page.getByRole("dialog").locator(".dp--main");
  await expect(calendar).toBeVisible();
  await expect(calendar, "drawn with our own styles").toHaveCSS("--dp-cell-size", "32px");
  await calendar.getByRole("button", { name: "Next month" }).click();
  // The page slides over, and both months are there while it does.
  const day = calendar.getByText("15", { exact: true });
  await expect(day).toHaveCount(1);
  await day.click();
}

async function openSendLater(page: Page) {
  const said = `later ${Date.now().toString(36)}`;
  await page.goto("/");
  await page
    .getByRole("link", { name: /General/i })
    .first()
    .click();
  await page.getByRole("textbox", { name: /message/i }).fill(said);
  const later = page.getByRole("button", { name: "Send later" });
  await expect(later).toBeEnabled();
  return { said, open: () => later.click() };
}

test("a message is scheduled for a day in the calendar", async ({ page }) => {
  const { said, open } = await openSendLater(page);
  await open();
  await chooseADay(page);

  const asked = page.waitForRequest((r) => r.method() === "POST" && /scheduled$/.test(r.url()));
  await page.getByRole("button", { name: "Schedule", exact: true }).click();
  const { id, sendAt, body } = await (await (await asked).response())!.json();
  try {
    expect(body).toBe(said);
    expect(new Date(sendAt).getDate()).toBe(15);
    await expect(page.getByText("Scheduled. It will send at the time you chose.")).toBeVisible();
  } finally {
    await page.request.delete(`/api/me/scheduled/${id}`);
  }
});

test("a status is set until a day in the calendar", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: "Your status" }).click();
  await page.getByRole("menuitem", { name: "Set a note or a time…" }).click();
  const dialog = page.getByRole("dialog", { name: "Set a status" });
  await dialog.getByLabel("Note").fill("Away");
  await dialog.getByLabel("Clear after").click();
  await page.getByRole("option", { name: "Choose a time…" }).click();
  await chooseADay(page);
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);

  const own = await (await page.request.get("/api/me/status")).json();
  await page.request.put("/api/me/status", { data: { status: "available", statusText: "" } });
  expect(own.statusText).toBe("Away");
  expect(new Date(own.expiresAt).getDate()).toBe(15);
});

for (const [missing, files] of [
  ["nothing", BUILT],
  ["everything but its styles", "**/_nuxt/*.css"],
  ["everything but the calendar", "**/_nuxt/*.js"],
] as const) {
  test(`it can be asked for again when ${missing} came`, async ({ page }) => {
    const { open } = await openSendLater(page);
    await page.route(files, (route) => route.abort());
    await open();

    const dialog = page.getByRole("dialog", { name: "Send later" });
    const words = dialog.getByRole("alert");
    await expect(words).toContainText("The calendar could not be loaded.");
    // The times beside it do not need it.
    await expect(dialog.getByRole("button", { name: /Tomorrow morning/ })).toBeEnabled();

    // Still nothing, and so still said.
    await words.getByRole("button", { name: "Try again" }).click();
    await expect(words).toContainText("The calendar could not be loaded.");

    await page.unroute(files);
    await words.getByRole("button", { name: "Try again" }).click();
    await chooseADay(page);
    await expect(dialog.getByRole("button", { name: "Schedule", exact: true })).toBeEnabled();
  });
}
