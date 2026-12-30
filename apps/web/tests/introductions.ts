import { expect, type Page } from "@playwright/test";

/** What an account that has had every introduction holds. */
export const SEEN = { seen: ["chat", "files", "codes"], reached: {} };

/**
 * Leaves the introduction a first arrival is given, as a person would, and
 * records the others as given too, so that they do not open over a
 * conversation later. For a page that has just signed in.
 */
export async function pastIntroductions(page: Page) {
  const record = async () =>
    ((await (await page.request.get("/api/me/preferences/tours")).json()) as { seen?: string[] })
      .seen ?? [];
  const before = await record();
  if (SEEN.seen.every((name) => before.includes(name))) return;

  // Waited for rather than asked about: the tour renders a moment after the
  // page, and isVisible() answers before it has. Allowed to find nothing.
  const tour = page.locator(".driver-popover");
  await tour.waitFor({ state: "visible", timeout: 5000 }).catch(() => {});
  if (await tour.count()) {
    await page.keyboard.press("Escape");
    await expect(tour).toHaveCount(0);
    // The page's own record first, or it would arrive after this one.
    await expect.poll(record).toContain("chat");
  }
  const saved = await page.request.put("/api/me/preferences/tours", { data: SEEN });
  expect(saved.ok(), await saved.text()).toBeTruthy();
}
