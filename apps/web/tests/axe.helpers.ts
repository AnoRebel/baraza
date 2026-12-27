import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

/**
 * What axe finds wrong with the page as it stands, or with the part of it a
 * selector names, by the rules this application is held to.
 *
 * WCAG 2.1 A and AA, which is the level most public bodies are held to and a
 * reasonable floor for something a community relies on. Deliberately not
 * "everything axe knows": best-practice rules include opinions this project
 * has not agreed to, and a check nobody believes is a check people learn to
 * skip.
 */
export async function violations(page: Page, part?: string) {
  // Colours part way through a fade are not the colours anybody reads.
  // Waited for by the fade as well as by the clock, which a slow computer outruns.
  await page.waitForTimeout(400);
  await page.evaluate(() =>
    Promise.allSettled(
      document
        .getAnimations()
        .filter(
          (one) =>
            one.playState === "running" && one.effect?.getComputedTiming().endTime !== Infinity,
        )
        .map((one) => one.finished),
    ).then(() => undefined),
  );
  /*
   * Firefox crashes when a page reads an element's `ariaLabelledByElements`
   * after a script outside the page has: here Playwright reads it first, to
   * find something by its role and name, and axe after it. Both read the
   * attribute itself where there is no such property.
   */
  if (page.context().browser()?.browserType().name() === "firefox") {
    await page.evaluate(() => {
      delete (Element.prototype as Partial<Element>).ariaLabelledByElements;
    });
  }
  const audit = new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]);
  const found = await (part ? audit.include(part) : audit).analyze();
  return found.violations.map(({ id, nodes }) => `${id}: ${nodes.map((n) => n.target).join(", ")}`);
}
