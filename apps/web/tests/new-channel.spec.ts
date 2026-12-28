import { expect, test } from "@playwright/test";

/*
 * Creating a channel, in a panel that is fetched when it is first opened: the
 * keyboard has to be in its first box that time as well, and every time after.
 */
test("a channel is created from the sidebar", async ({ page }, testInfo) => {
  const slug = `made-${testInfo.project.name}-${Date.now().toString(36)}`;
  const name = page.getByLabel("Name");
  await page.goto("/");

  await page.getByRole("button", { name: "New channel" }).click();
  await expect(name).toBeFocused();
  await page.keyboard.type("not a name");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("alert")).toContainText("Letters, digits");

  // Put away and opened again, with what was typed still there.
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(name).toHaveCount(0);
  await page.getByRole("button", { name: "New channel" }).click();
  await expect(name).toBeFocused();
  await expect(name).toHaveValue("not a name");

  await name.fill(slug);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/rooms\//);
  await expect(name).toHaveCount(0);
  await expect(page.getByRole("link", { name: slug })).toBeVisible();
});
