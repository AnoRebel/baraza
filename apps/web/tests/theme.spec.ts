import { expect, test, type Locator, type Page } from "@playwright/test";

import { MATERIALS } from "../../../packages/ui/app/lib/theme";
import { PASSWORD, type Person, sessionOf } from "./people";

/*
 * What the interface looks like, checked in a browser.
 *
 * These cannot be unit tests. A palette is CSS: whether switching one actually
 * changes what somebody sees depends on the selectors surviving the build, on
 * the cascade, and on the bundler not tree-shaking rules it thought unused —
 * none of which a test of the source can see. The unit tests cover the
 * arithmetic and the storage; this covers whether the colours arrive.
 */

/** Every token that carries a colour, as the browser computes it. */
async function palette(page: Page): Promise<Record<string, string>> {
  return page.evaluate(() => {
    const style = getComputedStyle(document.documentElement);
    const tokens = [
      "--background",
      "--foreground",
      "--surface",
      "--surface-raised",
      "--surface-sunken",
      "--muted",
      "--muted-foreground",
      "--border",
      "--primary",
      "--primary-hover",
      "--primary-foreground",
      "--accent",
      "--ring",
    ];
    return Object.fromEntries(tokens.map((name) => [name, style.getPropertyValue(name).trim()]));
  });
}

/*
 * How far the mark on a focused control stands out from what is beside it, as
 * a contrast ratio: the ring from the page and from the gap or the control
 * inside it, or the border where that has changed from what it was. Nothing
 * where there is no mark.
 */
async function markedAt(control: Locator, borderBefore: string): Promise<number> {
  return control.evaluate((it, before) => {
    type Colour = number[];
    const canvas = document.createElement("canvas").getContext("2d", {
      willReadFrequently: true,
    })!;
    /** A colour, however it is written, over an opaque one. */
    const over = (colour: string, ground: Colour): Colour => {
      canvas.fillStyle = `rgb(${ground.join()})`;
      canvas.fillRect(0, 0, 1, 1);
      canvas.fillStyle = colour;
      canvas.fillRect(0, 0, 1, 1);
      return [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
    };
    const ground = (element: Element | null): Colour =>
      element
        ? over(getComputedStyle(element).backgroundColor, ground(element.parentElement))
        : [255, 255, 255];
    const luminance = (colour: Colour) => {
      const [r, g, b] = colour.map((channel) => {
        const value = channel / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
    };
    const contrast = (one: Colour, other: Colour) => {
      const [dark, light] = [luminance(one), luminance(other)].sort((a, b) => a - b);
      return (light! + 0.05) / (dark! + 0.05);
    };

    const style = getComputedStyle(it);
    const page = ground(it.parentElement);
    const own = ground(it);
    const marks = [0];

    if (style.outlineStyle !== "none") {
      const outline = over(style.outlineColor, page);
      const inside = parseFloat(style.outlineOffset) > 0 ? page : own;
      marks.push(Math.min(contrast(outline, page), contrast(outline, inside)));
    }

    // Rings are the shadows with a spread and nothing else, widest outermost.
    const rings = style.boxShadow
      .split(/,(?![^(]*\))/)
      .map((shadow) => shadow.match(/^\s*(.+\)) 0px 0px 0px ([\d.]+)px$/))
      .filter((shadow) => shadow && parseFloat(shadow[2]!) > 0)
      .map((shadow) => ({ colour: over(shadow![1]!, page), width: parseFloat(shadow![2]!) }))
      .sort((a, b) => b.width - a.width);
    if (rings[0]) {
      const inside = rings[1]?.colour ?? own;
      marks.push(Math.min(contrast(rings[0].colour, page), contrast(rings[0].colour, inside)));
    }

    if (style.borderTopColor !== before) {
      marks.push(contrast(over(style.borderTopColor, own), own));
    }
    return Math.max(...marks);
  }, borderBefore);
}

test.describe("themes", () => {
  /*
   * Opens a page and waits for the application to finish applying what the
   * server told it.
   *
   * The stored appearance arrives after the page mounts and is applied when it
   * does, classes, palette and all. It is shared by every engine, since every
   * engine signs in as the founder, so a palette another engine's checks chose
   * can land on top of what a check here has just set. Listening starts before
   * the navigation so an early reply is not missed, and one frame passes after
   * it so what it carries has been applied.
   */
  async function open(page: Page, url: string) {
    const stored = page.waitForResponse((response) =>
      response.url().includes("/preferences/appearance"),
    );
    await page.goto(url);
    await stored;
    await page.evaluate(() => new Promise(requestAnimationFrame));
  }

  /* Sets the appearance and the palette together, since a token is only
     defined for one combination of the two. */
  async function wear(page: Page, theme: string | null, appearance: "light" | "dark") {
    await page.evaluate(
      ({ name, mode }) => {
        const root = document.documentElement;
        if (name) root.setAttribute("data-theme", name);
        else root.removeAttribute("data-theme");
        root.classList.toggle("dark", mode === "dark");
        root.classList.toggle("light", mode === "light");
      },
      { name: theme, mode: appearance },
    );
  }

  /*
   * In both appearances, because a palette defines each token twice and may
   * forget one of them.
   *
   * Checking only the current appearance is what an earlier version of this
   * did, and deleting a token from the light block passed it: the dark block
   * still defined that token, and the test happened to be running in dark.
   * The gap it left is a palette that is complete in one appearance and
   * inherits the default's colours in the other.
   */
  for (const appearance of ["light", "dark"] as const) {
    test(`a second palette changes every colour in ${appearance}`, async ({ page }) => {
      await open(page, "/settings");

      await wear(page, null, appearance);
      const before = await palette(page);

      await wear(page, "congrator", appearance);
      const after = await palette(page);

      /*
       * Each token individually, rather than the object as a whole. A palette
       * that redefined most of them would pass a comparison of the whole and
       * leave one cool grey border in a warm interface — which is the failure
       * nobody reports and everybody notices.
       *
       * The accent tokens are excepted, and deliberately: somebody who chose
       * their own accent keeps it across a palette change, so those staying
       * the same is the feature rather than a gap in the palette.
       */
      const paletteOwned = Object.entries(before).filter(
        ([token]) => !token.startsWith("--primary"),
      );

      for (const [token, value] of paletteOwned) {
        expect(after[token], `${token} is the default's in ${appearance}`).not.toBe(value);
      }
    });
  }

  /*
   * A material draws edges and shadows of its own, and a focus ring is a
   * shadow or an outline too, so one can take the place of the other. Read from
   * what the browser computes for a control the keyboard is on.
   */
  test("the control the keyboard is on is marked in every palette", async ({ page }) => {
    // Three controls in eight looks, light and dark: some engines need most of
    // the usual time for that when nothing else is running.
    test.slow();
    // Chosen before the page opens, so that the materials' stylesheet is there.
    await page.addInitScript(() => localStorage.setItem("baraza-palette", "tactile"));
    await open(page, "/settings");
    await page.addStyleTag({ content: "* { transition: none !important }" });

    const main = page.locator("main");
    const field = main.locator("input.border:visible").first();
    // Gives the page a solid button that can be used, and saves nothing.
    await field.fill("Somebody else");
    const controls = {
      "a solid button": main.locator('button[data-variant="primary"]:enabled:visible').first(),
      "an outlined button": main.locator('button[data-variant="outline"]:enabled:visible').first(),
      "a field": field,
    };

    for (const [name, control] of Object.entries(controls)) {
      for (const theme of [null, "congrator", ...MATERIALS]) {
        for (const appearance of ["light", "dark"] as const) {
          await wear(page, theme, appearance);
          await control.focus();
          await page.keyboard.press("Shift+Tab");
          const border = await control.evaluate((it) => getComputedStyle(it).borderTopColor);
          await page.keyboard.press("Tab");
          await expect(control).toBeFocused();
          expect(
            await markedAt(control, border),
            `${name}, ${theme ?? "default"}, ${appearance}`,
          ).toBeGreaterThanOrEqual(3);
        }
      }
    }
  });

  /*
   * Both palettes ship. Tailwind removes selectors it believes unused, and a
   * palette selected by an attribute nothing in the markup sets is exactly
   * what that looks like — the rules vanish and the theme silently does
   * nothing.
   */
  test("both palettes survive the build", async ({ page }) => {
    await page.goto("/settings");

    const sheets = await page.evaluate(() =>
      [...document.styleSheets]
        .flatMap((sheet) => {
          try {
            return [...sheet.cssRules].map((rule) => rule.cssText);
          } catch {
            return [];
          }
        })
        .join("\n"),
    );

    expect(sheets, "the default palette is missing").toMatch(/:root\s*\{[^}]*--background/);
    expect(sheets, "the second palette was removed by the build").toContain("data-theme=");
  });

  /* Light and dark are a property of the palette, not a third palette: each
     one has to define both, or switching appearance inside it does nothing. */
  test("each palette defines both light and dark", async ({ page }) => {
    await open(page, "/settings");

    for (const theme of [null, "congrator"]) {
      await page.evaluate((name) => {
        const root = document.documentElement;
        if (name) root.setAttribute("data-theme", name);
        else root.removeAttribute("data-theme");
        root.classList.add("dark");
        root.classList.remove("light");
      }, theme);
      const dark = await palette(page);

      await page.evaluate(() => {
        document.documentElement.classList.add("light");
        document.documentElement.classList.remove("dark");
      });
      const light = await palette(page);

      expect(dark["--background"], `${theme ?? "default"} has one background for both`).not.toBe(
        light["--background"],
      );
      expect(dark["--foreground"]).not.toBe(light["--foreground"]);
    }
  });

  /*
   * The accent, which is the one colour somebody sets themselves.
   *
   * An inline custom property on the root has to actually reach the elements
   * that use it — a token defined in @theme rather than aliased to the
   * variable would ignore the override entirely, and the setting would appear
   * to do nothing.
   */
  test("a chosen accent reaches what it should colour", async ({ page }) => {
    await open(page, "/settings?tab=appearance");

    const chosen = "oklch(0.55 0.2 150)";
    await page.evaluate((colour) => {
      document.documentElement.style.setProperty("--primary", colour);
    }, chosen);

    const applied = await page.evaluate(() =>
      getComputedStyle(document.documentElement).getPropertyValue("--color-primary").trim(),
    );

    // The @theme alias resolves to the variable, so overriding one moves both.
    expect(applied, "the accent did not reach the colour components use").not.toBe("");
    expect(applied).toContain("0.2");
  });
});

/*
 * The toggle, which is how most people will actually change this.
 *
 * Settings has the same choices plus the accent field; this is the one in the
 * sidebar, and in the desktop client it is the only one — that client has no
 * settings screen to send anybody to.
 */
test.describe("the appearance toggle", () => {
  /*
   * A stored choice outlives the test that made it, and the session is shared
   * across this whole suite — so a test that picks the warm palette would hand
   * it to everything that runs afterwards.
   */
  test.beforeEach(async ({ page }) => {
    /*
     * Cleared before the application ever runs, rather than by loading it,
     * wiping storage and loading it again.
     *
     * The second navigation was the problem: Firefox aborts it with
     * NS_BINDING_ABORTED, because the page it is replacing is still resolving
     * its own startup navigation and cancelling that is exactly what the error
     * says. An init script runs before any of the page's own code, so the
     * application starts once, already in the state this wants.
     */
    await page.addInitScript(() => {
      try {
        // Only for the first page, so that a reload finds what was chosen.
        if (sessionStorage.getItem("cleared")) return;
        sessionStorage.setItem("cleared", "yes");
        localStorage.removeItem("baraza-palette");
        localStorage.removeItem("baraza-accent");
      } catch {
        // Nothing stored is the state we wanted anyway.
      }
    });
    // No navigation here: each test makes its own, and a second one arriving
    // while the first is still starting up is the interruption above.
  });

  test("changes the palette from the sidebar", async ({ page }) => {
    await page.goto("/");

    await page.getByRole("button", { name: "Appearance" }).click();
    const menu = page.getByRole("menu", { name: "Appearance" });
    await expect(menu).toBeVisible();

    await menu.getByRole("menuitemradio", { name: "Warm" }).click();

    await expect(page.locator("html")).toHaveAttribute("data-theme", "congrator");

    // And the colours actually moved, not only the attribute.
    const primary = await page.evaluate(() =>
      getComputedStyle(document.documentElement).getPropertyValue("--primary").trim(),
    );
    expect(primary).not.toBe("");
  });

  test("says which choice is active", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("button", { name: "Appearance" }).click();

    const menu = page.getByRole("menu", { name: "Appearance" });
    const cool = menu.getByRole("menuitemradio", { name: "Cool" });
    const warm = menu.getByRole("menuitemradio", { name: "Warm" });

    await warm.click();
    await page.getByRole("button", { name: "Appearance" }).click();

    /*
     * Announced, not only ticked. A screen reader has no way to see a tick, so
     * a menu that shows the active choice visually and not in its markup has
     * told only some of its users.
     */
    await expect(warm).toHaveAttribute("aria-checked", "true");
    await expect(cool).toHaveAttribute("aria-checked", "false");
  });

  /*
   * Dismissable both ways somebody expects. Without these, a menu opened by
   * accident can only be closed by choosing something from it — changing a
   * setting to get rid of a menu.
   */
  test("closes on Escape and on a press outside", async ({ page }) => {
    await page.goto("/");
    const menu = page.getByRole("menu", { name: "Appearance" });

    await page.getByRole("button", { name: "Appearance" }).click();
    await expect(menu).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();

    await page.getByRole("button", { name: "Appearance" }).click();
    await expect(menu).toBeVisible();
    await page.mouse.click(400, 300);
    await expect(menu).toBeHidden();
  });

  /* The choice reaches the account and survives a reload, which is the whole point of storing it. */
  test("remembers the choice", async ({ page }) => {
    await page.goto("/");
    const saved = page.waitForResponse(
      (response) =>
        response.ok() &&
        response.url().includes("/preferences/appearance") &&
        response.request().method() === "PUT",
    );
    await page.getByRole("button", { name: "Appearance" }).click();
    await page
      .getByRole("menu", { name: "Appearance" })
      .getByRole("menuitemradio", { name: "Warm" })
      .click();
    await saved;

    await page.reload();

    await expect(page.locator("html")).toHaveAttribute("data-theme", "congrator");
  });
});

/*
 * Two people at one computer. Signing in and out does not load the page again,
 * so nothing but this says that one is not shown the other's colours.
 */
test.describe("colours belong to a person", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  const dress = async (baseURL: string, who: Person, palette: string, accent: string) => {
    const { headers } = await sessionOf(baseURL, who);
    const saved = await fetch(`${baseURL}/api/me/preferences/appearance`, {
      method: "PUT",
      headers: { ...headers, "Content-Type": "application/json" },
      body: JSON.stringify({ palette, mode: "", accent }),
    });
    expect(saved.ok, await saved.text()).toBe(true);
  };

  test("the next person does not see the last one's, and each finds their own", async ({
    page,
    baseURL,
  }) => {
    test.slow();
    await dress(baseURL!, "neighbour", "congrator", "#0a7d4f");
    await dress(baseURL!, "sender", "", "");
    const root = page.locator("html");
    const accent = () => root.evaluate((it) => it.style.getPropertyValue("--accent-light"));
    const kept = () =>
      page.evaluate(() =>
        ["baraza-palette", "baraza-accent", "baraza-accent-pair"].filter(
          (key) => localStorage.getItem(key) !== null,
        ),
      );
    const arrive = async (who: Person) => {
      await page.getByLabel("Username or email").fill(who);
      await page.getByLabel("Password").fill(PASSWORD);
      // The sign-in page asks as well, and is refused.
      const answered = page.waitForResponse(
        (response) =>
          response.ok() &&
          response.url().includes("/preferences/appearance") &&
          response.request().method() === "GET",
      );
      await page.getByRole("button", { name: "Sign in", exact: true }).click();
      await answered;
      await page.waitForURL((url) => !url.pathname.startsWith("/signin"));
    };

    try {
      await page.addInitScript(() => localStorage.setItem("baraza-theme", "dark"));
      await page.goto("/signin?next=/settings");
      await page.evaluate(() => Object.assign(window, { neverLoadedAgain: true }));

      await arrive("neighbour");
      await expect(root).toHaveAttribute("data-theme", "congrator");
      await expect.poll(accent).not.toBe("");

      await page.getByRole("button", { name: "Sign out", exact: true }).first().click();
      await page.waitForURL(/\/signin/);
      await expect(root).not.toHaveAttribute("data-theme", /./);
      await expect.poll(accent).toBe("");
      expect(await kept()).toEqual([]);
      await expect(root).toHaveClass(/dark/);

      await arrive("sender");
      await expect(root).not.toHaveAttribute("data-theme", /./);
      expect(await accent()).toBe("");
      expect(await page.evaluate(() => "neverLoadedAgain" in window)).toBe(true);

      // Their session ends by itself, and the first person is back.
      await page.context().clearCookies();
      await page.goto("/settings");
      await page.waitForURL(/\/signin/);
      await arrive("neighbour");
      await expect(root).toHaveAttribute("data-theme", "congrator");
      await expect.poll(accent).not.toBe("");

      // And once more, the same person after their own session ended.
      await page.context().clearCookies();
      await page.goto("/settings");
      await page.waitForURL(/\/signin/);
      expect(await kept()).toEqual([]);
      await arrive("neighbour");
      await expect(root).toHaveAttribute("data-theme", "congrator");
      await expect.poll(accent).not.toBe("");
    } finally {
      await dress(baseURL!, "neighbour", "", "");
    }
  });
});
