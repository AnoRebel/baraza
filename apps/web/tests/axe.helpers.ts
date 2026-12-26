import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

/** What axe finds wrong with the page as it stands, by the rules this application is held to. */
export async function violations(page: Page) {
  // Colours part way through a fade are not the colours anybody reads.
  await page.waitForTimeout(400);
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
  const found = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
    .analyze();
  return found.violations.map(({ id, nodes }) => `${id}: ${nodes.map((n) => n.target).join(", ")}`);
}
