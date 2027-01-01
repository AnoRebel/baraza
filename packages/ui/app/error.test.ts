// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, expect, it, vi } from "vitest";
import * as vue from "vue";

import { crashDetails } from "./lib/crash";
import { resolveLanguage } from "./lib/interface";
import { compileComponent, showComponent } from "./lib/testing/compile";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/*
 * The last thing that can be shown. What fails here leaves an empty page, so
 * it has to manage without whatever had failed before it.
 */
it("is shown in the device's language where preferences cannot be read", () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["sw-TZ"]);
  const { computed, onMounted, useTemplateRef } = vue;
  for (const [name, given] of Object.entries({ computed, onMounted, useTemplateRef }))
    vi.stubGlobal(name, given);
  vi.stubGlobal("useRuntimeConfig", () => ({ public: { version: "1" } }));
  vi.stubGlobal("useInterfacePreferences", () => {
    throw new DOMException("blocked", "SecurityError");
  });
  const page = showComponent(
    compileComponent(join(import.meta.dirname, "error.vue"), {
      "#layers/ui/app/lib/crash": { crashDetails },
      "#layers/ui/app/lib/interface": { resolveLanguage },
    }),
    { error: { status: 404 } },
  );
  expect(page.root.textContent).toContain("Hakuna kitu kwenye anwani hii");
  page.close();
});
