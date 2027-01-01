// @vitest-environment jsdom
import { join } from "node:path";

import * as vue from "vue";
import { afterEach, expect, it, vi } from "vitest";

import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";

/* Whose password it is asked for, on every page that asks for one. */

let current = "";
const servers = vue.ref<{ url: string; current: boolean }[]>([]);
for (const name of ["computed", "onMounted"] as const) vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useServers", () => ({
  servers,
  refresh: async () => {
    servers.value = ["https://a.example", current]
      .filter(Boolean)
      .map((url) => ({ url, current: url === current }));
  },
}));

let shown: ReturnType<typeof showComponent>;
afterEach(() => shown.close());
const address = () => shown.root.querySelector("[data-address]");

it("says the whole address that is signed in to, and never cuts it off", async () => {
  current = `https://mybaraza.org.${"a-long-name.".repeat(12)}example`;
  shown = showComponent(compileComponent(join(import.meta.dirname, "auth.vue")), {});
  await settled();
  expect(address()!.textContent!.trim()).toBe(current);
  expect(address()!.className).toContain("break-all");
  expect(address()!.className).not.toMatch(/truncate|line-clamp|overflow/);

  servers.value = [{ url: "https://b.example", current: true }];
  await settled();
  expect(address()!.textContent!.trim()).toBe("https://b.example");
});

it("says nothing where none is chosen", async () => {
  current = "";
  servers.value = [];
  shown = showComponent(compileComponent(join(import.meta.dirname, "auth.vue")), {});
  await settled();
  expect(address()).toBeNull();
});

it("offers the languages where nobody is signed in yet", () => {
  const LanguageChooser = { render: () => vue.h("i", { "data-languages": "" }) };
  const layout = compileComponent(join(import.meta.dirname, "auth.vue"));
  shown = showComponent(layout, {}, { LanguageChooser });
  expect(shown.root.querySelector("[data-languages]")).not.toBeNull();
});
