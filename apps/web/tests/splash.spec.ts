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

/** The first page is there and the splash is not, however long a slow device takes. */
async function opened(page: Page) {
  await expect(signIn(page)).toBeVisible({ timeout: 20_000 });
  await expect(page.locator(SPLASH)).toHaveCount(0, { timeout: 10_000 });
}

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

/** Stops every animation of the splash at one moment, counted from its start. */
const at = (page: Page, moment: number) =>
  page.locator(SPLASH).evaluate((splash, time) => {
    for (const animation of splash.getAnimations({ subtree: true })) {
      animation.pause();
      animation.currentTime = time;
    }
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
    await opened(page);
    expect(await wrapper.evaluate((it) => it.isConnected)).toBe(false);
  });

  test("somebody who put it away sees the plain ground instead", async ({ page }) => {
    await remember(page, { "baraza-hidden": '["splash"]' });
    let letGo!: () => void;
    const held = new Promise<void>((resolve) => (letGo = resolve));
    await page.route(/\/_nuxt\/.*\.js/, async (route) => {
      await held;
      await route.continue().catch(() => {});
    });
    await page.goto("/signin", { waitUntil: "commit" });
    await expect(page.locator(SPLASH)).toBeVisible();
    await expect(words(page)).toBeHidden();
    await expect(page.locator(`${SPLASH} div`)).toBeHidden();
    letGo();
    await opened(page);
  });

  test("a start that is over at once shows nothing of it", async ({ page }) => {
    await openSlowly(page);
    await at(page, 100);
    await expect(words(page)).toHaveCSS("opacity", "0");
    await expect(page.locator(`${SPLASH} div`)).toHaveCSS("opacity", "0");
  });

  test("the first page never waits for it", async ({ page }) => {
    const letGo = await openSlowly(page);
    // Stopped while the bubbles are still coming in, and they never finish:
    // a page that waited for them would never be there.
    await at(page, 300);
    letGo();
    await opened(page);
  });

  test("an address that leads nowhere says so, with nothing over it", async ({ page }) => {
    await page.goto("/no/such/page");
    await expect(
      page.getByRole("heading", { name: "There is nothing at this address" }),
    ).toBeVisible();
    await expect(page.locator(SPLASH)).toHaveCount(0);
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
      await opened(page);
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
      await page.waitForTimeout(9_000);
      await expect(words(page)).toBeVisible();
      await expect(words(page)).toBeHidden({ timeout: 10_000 });
      await page.waitForTimeout(1_000);
      await expect(words(page)).toBeHidden();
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

  test("the mark takes the colour somebody chose, in dark too", async ({ page }) => {
    // Pale, so that the shade made for dark could not carry white.
    const pair = deriveAccent("#ffd84d") as AccentPair;
    await remember(page, {
      "baraza-theme": "dark",
      "baraza-accent": "#ffd84d",
      "baraza-accent-pair": JSON.stringify(pair),
    });
    await openSlowly(page);
    const { bubble, tile } = await colours(page);
    expect(contrastRatio(tile!, pair.light)!).toBeLessThan(1.02);
    expect(bubble).toBe("#ffffff");
    expect(contrastRatio(bubble!, tile!)!).toBeGreaterThanOrEqual(3);
  });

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
    await opened(page);
    expect(await accent()).toBe(pair.light);
  });
});

/**
 * As the browser paints them, whatever way they are written: the splash's own
 * ground while it is there, and the page's after.
 */
const colours = (page: Page) =>
  page.evaluate(() => {
    const canvas = document.createElement("canvas").getContext("2d")!;
    const hex = (colour: string) => {
      canvas.fillStyle = colour;
      canvas.fillRect(0, 0, 1, 1);
      const pixel = [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
      return `#${pixel.map((channel) => channel.toString(16).padStart(2, "0")).join("")}`;
    };
    const splash = document.querySelector("#splash");
    const of = (part: string, property: "color" | "backgroundColor" | "fill") => {
      const found = splash?.querySelector(part);
      return found && hex(getComputedStyle(found)[property]);
    };
    return {
      ground: hex(getComputedStyle(splash ?? document.body).backgroundColor),
      words: of("p", "color"),
      tile: of("div", "backgroundColor"),
      bubble: of("svg + svg", "fill"),
    };
  });

/**
 * The words can be read, the mark is Baraza's own, and the ground is the one
 * the application then has.
 */
async function readableOnOneGround(page: Page, stored: Record<string, string>) {
  await remember(page, stored);
  const letGo = await openSlowly(page);

  const opening = await colours(page);
  expect(contrastRatio(opening.words!, opening.ground)!).toBeGreaterThanOrEqual(7);
  // White, as on the icon, except where high contrast has its own pair.
  expect(opening.bubble).toBe(stored["baraza-contrast"] ? "#000000" : "#ffffff");
  expect(contrastRatio(opening.bubble!, opening.tile!)!).toBeGreaterThanOrEqual(3);

  letGo();
  await opened(page);
  expect((await colours(page)).ground).toBe(opening.ground);
}
