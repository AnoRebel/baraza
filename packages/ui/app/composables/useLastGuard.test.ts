// @vitest-environment jsdom
import { expect, it, vi } from "vitest";
import * as vue from "vue";

import { settled } from "../lib/testing/compile";
import { useLastGuard } from "./useLastGuard";

/** What the page for what nothing else answers is given. */
async function givenFor(part: vue.Component) {
  const showError = vi.fn();
  vi.stubGlobal("showError", showError);
  vi.spyOn(console, "error").mockImplementation(() => {});
  const app = vue.createApp({
    setup: () => {
      useLastGuard();
      return () => vue.h(part);
    },
  });
  app.config.warnHandler = () => {};
  app.mount(document.createElement("div"));
  await settled();
  app.unmount();
  return showError.mock.calls[0]?.[0];
}

it("is not that there is nothing at the address, whatever the error says", async () => {
  const refused = Object.assign(new Error("no such room"), { status: 404 });
  const given = await givenFor(() => {
    throw refused;
  });
  expect(given.cause).toBe(refused);
  expect(given.status ?? given.statusCode).toBeUndefined();
});

it("is shown for a layout that never came", async () => {
  const given = await givenFor(vue.defineAsyncComponent(() => Promise.reject(new Error("lost"))));
  expect(given.cause.message).toBe("lost");
});
