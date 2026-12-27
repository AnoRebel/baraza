import { expect, test } from "@playwright/test";

import { violations } from "./axe.helpers";

/*
 * What each version brought, read again from Help.
 */
test("Help says what is new up to the version running", async ({ page, baseURL }) => {
  // What the baraza serves may be newer than the page somebody has open.
  let asked = 0;
  await page.route("**/whats-new.json", async (route) => {
    asked++;
    await route.fulfill({ json: [] });
  });

  await page.goto("/help");
  await page.getByRole("link", { name: /What's new/ }).click();
  await expect(page.getByRole("heading", { name: "What's new" })).toBeVisible();
  await expect(page).toHaveTitle(/What's new/);

  const versions = page.getByRole("heading", { name: /^Baraza \d/ });
  const { version } = await page.evaluate(() => window.__NUXT__!.config!.public as never);
  await expect(versions.first()).toHaveText(`Baraza ${String(version).replace(/\.0$/, "")}`);
  await expect(page.getByText("A new name: Baraza.")).toBeVisible();
  expect(await violations(page)).toEqual([]);

  await page.context().addCookies([{ name: "user-locale", value: "sw", url: baseURL! }]);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Mapya" }).first()).toBeVisible();
  await expect(page.getByText("Jina jipya: Baraza.")).toBeVisible();
  expect(asked).toBe(0);
});
