import { expect, type Page, test } from "@playwright/test";

import {
  type AccentPair,
  contrastRatio,
  deriveAccent,
  PALETTES,
} from "../../../packages/ui/app/lib/theme";

/*
 * What somebody sees while Baraza opens: the two speech bubbles and "Karibu
 * barazani", in the page itself, gone as soon as the first page is ready.
 *
 * Signed out throughout, so none of this spends a sign-in.
 */
test.use({ storageState: { cookies: [], origins: [] }, serviceWorkers: "block" });

const SPLASH = "#splash";
const words = (page: Page) => page.locator(`${SPLASH} p`);
const signIn = (page: Page) => page.getByRole("button", { name: "Sign in", exact: true });

/** What this device remembers, there before the page looks. */
const remember = (page: Page, stored: Record<string, string>) =>
  page.addInitScript((entries) => {
    for (const [key, value] of Object.entries(entries)) localStorage.setItem(key, value);
  }, stored);

/** Opens the sign-in page with every script held back, until the answer is called. */
async function openSlowly(page: Page): Promise<() => void> {
  let letGo!: () => void;
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route(/\/_nuxt\/.*\.js/, async (route) => {
    await held;
    await route.continue().catch(() => {});
  });
  await page.goto("/signin", { waitUntil: "commit" });
  await expect(words(page)).toHaveCSS("opacity", "1");
  return letGo;
}

/** Moves every animation of the splash to one moment, counted from its start. */
const at = (page: Page, moment: number) =>
  page.locator(SPLASH).evaluate((splash, time) => {
    for (const animation of splash.getAnimations({ subtree: true })) animation.currentTime = time;
  }, moment);

test.describe("while Baraza opens", () => {
  test("the splash is there before any script, and nothing of it is left after", async ({
    page,
  }) => {
    const letGo = await openSlowly(page);
    await expect(words(page)).toHaveText("Karibu barazani");
    await expect(words(page)).toHaveAttribute("lang", "sw");
    await expect(page.locator(`${SPLASH} svg`)).toHaveCount(2);
    // Its own letters, from the page: nothing else was asked for.
    expect(await page.evaluate(() => document.fonts.check('650 28px "Splash"', "Karibu"))).toBe(
      true,
    );

    const wrapper = await page.locator(SPLASH).evaluateHandle((splash) => splash.parentElement!);
    letGo();
    await expect(signIn(page)).toBeVisible();
    await expect(page.locator(SPLASH)).toHaveCount(0);
    expect(await wrapper.evaluate((it) => it.isConnected)).toBe(false);
  });

  test("a start that is over at once shows nothing of it", async ({ page }) => {
    await openSlowly(page);
    await at(page, 100);
    await expect(words(page)).toHaveCSS("opacity", "0");
    await expect(page.locator(`${SPLASH} div`)).toHaveCSS("opacity", "0");
  });

  test("the first page never waits for it", async ({ page }) => {
    await page.addInitScript(() => {
      const seen: { page?: number; gone?: number } = {};
      Object.assign(window, { seen });
      new MutationObserver(() => {
        if (!document.querySelector("#__nuxt button")) return;
        seen.page ??= performance.now();
        if (!document.getElementById("splash")) seen.gone ??= performance.now();
      }).observe(document, { childList: true, subtree: true });
    });
    await page.goto("/signin");
    await expect(page.locator(SPLASH)).toHaveCount(0);
    await page.waitForFunction(() => (window as unknown as { seen: { gone?: number } }).seen.gone);
    const seen = await page.evaluate(
      () => (window as unknown as { seen: { page: number; gone: number } }).seen,
    );
    // The fade is 200 ms and the rest is room for a busy machine, but not enough
    // for the bubbles to finish coming in.
    expect(seen.gone - seen.page).toBeLessThan(700);
  });

  test("it takes neither the keyboard nor the pointer, and is not read out", async ({ page }) => {
    await openSlowly(page);
    expect(await page.locator("body").ariaSnapshot()).not.toContain("Karibu");
    const { focusable, touched } = await page.locator(SPLASH).evaluate((splash) => ({
      focusable: splash.querySelectorAll("a, button, input, [tabindex]").length,
      touched: splash.contains(document.elementFromPoint(innerWidth / 2, innerHeight / 2)),
    }));
    expect(focusable).toBe(0);
    expect(touched).toBe(false);
  });

  for (const motion of ["reduced", "off"]) {
    test(`with motion ${motion} it stands still and goes without a fade`, async ({ page }) => {
      await remember(page, { "baraza-motion": motion });
      await page.addInitScript(() => {
        const animate = Element.prototype.animate;
        Element.prototype.animate = function (...how) {
          if (this.id === "splash") document.documentElement.dataset.faded = "";
          return animate.apply(this, how);
        };
      });
      const letGo = await openSlowly(page);
      // Everything has settled but the limit that would take it away.
      const moving = () =>
        page.locator(SPLASH).evaluate((splash) =>
          splash
            .getAnimations({ subtree: true })
            .filter((it) => it.playState !== "finished")
            .map((it) => (it as CSSAnimation).animationName),
        );
      await expect.poll(moving).toEqual(["splash-end"]);

      letGo();
      await expect(signIn(page)).toBeVisible();
      await expect(page.locator(SPLASH)).toHaveCount(0);
      expect(await page.locator("html").getAttribute("data-faded")).toBeNull();
    });
  }

  for (const motion of ["full", "off"]) {
    test(`if Baraza never starts, it gives way by itself, with motion ${motion}`, async ({
      page,
    }) => {
      await remember(page, { "baraza-motion": motion });
      await page.route(/\/_nuxt\/.*\.js/, (route) => route.abort());
      await page.goto("/signin", { waitUntil: "commit" });
      await expect(words(page)).toHaveCSS("opacity", "1");
      // Long enough for a slow connection, and then gone for good. Waited for
      // rather than wound forward: one that only gave way when wound forward
      // was left on the screen by two of the three engines.
      await page.waitForTimeout(12_000);
      await expect(words(page)).toBeVisible();
      await expect(words(page)).toBeHidden({ timeout: 6_000 });
    });
  }

  for (const appearance of ["light", "dark"]) {
    for (const palette of PALETTES) {
      test(`readable, on one ground, in ${palette} ${appearance}`, ({ page }) =>
        readableOnOneGround(page, { "baraza-theme": appearance, "baraza-palette": palette }));
    }
  }
  test("readable, on one ground, in high contrast", ({ page }) =>
    readableOnOneGround(page, { "baraza-theme": "light", "baraza-contrast": "more" }));

  test("the mark takes the colour somebody chose, and it stays chosen", async ({ page }) => {
    const pair = deriveAccent("#0a7d4f") as AccentPair;
    await remember(page, {
      "baraza-theme": "light",
      "baraza-accent": "#0a7d4f",
      "baraza-accent-pair": JSON.stringify(pair),
    });
    const letGo = await openSlowly(page);
    const accent = () =>
      page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--primary"));
    expect(await accent()).toBe(pair.light);

    letGo();
    await expect(signIn(page)).toBeVisible();
    await expect(page.locator(SPLASH)).toHaveCount(0);
    expect(await accent()).toBe(pair.light);
  });
});

/** The words can be read, and the ground is the one the application then has. */
async function readableOnOneGround(page: Page, stored: Record<string, string>) {
  await remember(page, stored);
  const letGo = await openSlowly(page);
  // As the browser paints them, whatever way they are written.
  const colours = () =>
    page.evaluate(() => {
      const canvas = document.createElement("canvas").getContext("2d")!;
      const hex = (colour: string) => {
        canvas.fillStyle = colour;
        canvas.fillRect(0, 0, 1, 1);
        const pixel = [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
        return `#${pixel.map((channel) => channel.toString(16).padStart(2, "0")).join("")}`;
      };
      const said = document.querySelector("#splash p");
      return {
        ground: hex(getComputedStyle(document.body).backgroundColor),
        words: said && hex(getComputedStyle(said).color),
      };
    });

  const opening = await colours();
  expect(contrastRatio(opening.words!, opening.ground)!).toBeGreaterThanOrEqual(7);

  letGo();
  await expect(signIn(page)).toBeVisible();
  await expect(page.locator(SPLASH)).toHaveCount(0);
  expect((await colours()).ground).toBe(opening.ground);
}
