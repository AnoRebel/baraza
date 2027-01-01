import type { Page } from "@playwright/test";

/**
 * Has the interface speak a language from the next page on, as somebody who
 * chose it there before. Where that is kept is LANGUAGE_STORAGE_KEY in
 * packages/ui/app/lib/interface.ts.
 */
export const speak = (page: Page, language: "en" | "sw") =>
  page.context().addInitScript((chosen) => {
    try {
      localStorage.setItem("baraza-language", chosen);
    } catch {
      // An empty page has nowhere to keep it.
    }
  }, language);
