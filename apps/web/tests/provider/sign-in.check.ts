import { expect, test, type Page } from "@playwright/test";

const password = process.env.BARAZA_TEST_PASSWORD!;

/** Goes to the provider's page, where somebody says which account is theirs. */
async function toProvider(page: Page, from = "/signin") {
  await page.goto(from);
  await page.getByRole("button", { name: "Test Provider" }).click();
  await expect(page.getByRole("link", { name: "decline" })).toBeVisible();
}

const choose = (page: Page, account: string) => page.getByRole("link", { name: account }).click();

/** Who the server says is signed in here, once the page has gone on. */
async function signedInAs(page: Page) {
  await expect(page).not.toHaveURL(/signin|authorize/);
  const me = await page.request.get("/api/me");
  return ((await me.json()) as { username?: string }).username;
}

test("somebody new is signed in where they began", async ({ page }) => {
  await toProvider(page);
  await choose(page, "juma");
  expect(await signedInAs(page)).toBe("juma");
});

test("two tabs each finish their own", async ({ context }) => {
  const [first, second] = [await context.newPage(), await context.newPage()];
  await toProvider(first);
  await toProvider(second);
  await choose(second, "neema");
  expect(await signedInAs(second)).toBe("neema");
  await choose(first, "zawadi");
  expect(await signedInAs(first)).toBe("zawadi");
});

test("another browser is told that it has expired, and this one goes on", async ({
  page,
  browser,
}) => {
  await toProvider(page);
  const back = await page.getByRole("link", { name: "juma" }).getAttribute("href");
  const elsewhere = await browser.newContext();
  const other = await elsewhere.newPage();
  await other.goto(back!);
  await expect(other.getByRole("status")).toContainText("took too long");
  await elsewhere.close();

  await choose(page, "juma");
  expect(await signedInAs(page)).toBe("juma");
});

test("declining is said plainly, and the form is there again", async ({ page }) => {
  await toProvider(page);
  await choose(page, "decline");
  await page.getByRole("button", { name: "Back to sign in" }).click();
  await expect(page.getByRole("button", { name: "Test Provider" })).toBeVisible();
});

test("an account with the same address is connected with its password", async ({ page }) => {
  await toProvider(page);
  await choose(page, "asha");
  await page.getByLabel("Password").fill("not the password");
  await page.getByRole("button", { name: "Connect and sign in" }).click();
  await expect(page.getByRole("alert")).toContainText("the password is incorrect");
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Connect and sign in" }).click();
  expect(await signedInAs(page)).toBe("asha");
});

test("an account of one's own is made and named", async ({ page }) => {
  await toProvider(page);
  await choose(page, "amina");
  await page.getByRole("button", { name: "Create a separate account" }).click();
  // The name the provider gives is taken here.
  await page.getByLabel("Username").fill("amina-wa-pili");
  await page.getByRole("button", { name: "Create account" }).click();
  expect(await signedInAs(page)).toBe("amina-wa-pili");
});

test("somebody who comes by another address is signed in at the server's own", async ({
  page,
  baseURL,
}) => {
  await toProvider(page, baseURL!.replace("localhost", "127.0.0.1") + "/signin");
  await choose(page, "juma");
  expect(await signedInAs(page)).toBe("juma");
  expect(new URL(page.url()).origin).toBe(baseURL);
});
