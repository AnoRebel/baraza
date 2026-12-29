// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, expect, it, vi } from "vitest";
import * as vue from "vue";

import * as crash from "../lib/crash";
import { compileComponent, settled } from "../lib/testing/compile";

/* A message that cannot be drawn leaves a line, and every other its place. */

for (const name of ["h", "nextTick", "onErrorCaptured", "shallowRef"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key, $ts: (key: string) => key }));
vi.spyOn(console, "error").mockImplementation(() => {});

/** Fails in a part of itself, as a link's card or a file would. */
const Card = vue.defineComponent({
  props: ["words"],
  setup: (props) => () => vue.h("b", (props.words as string).toUpperCase()),
});
const TimelineMessage = vue.defineComponent({
  props: ["message"],
  setup: (props) => () => vue.h("p", [vue.h(Card, { words: props.message.body })]),
});
const TimelineGroup = compileComponent(join(import.meta.dirname, "TimelineGroup.vue"), {
  "#layers/ui/app/components/TimelineMessage.vue": TimelineMessage,
  "#layers/ui/app/components/ui/avatar": { Avatar: () => null },
  "#layers/ui/app/components/ui/message": {
    MessageGroup: vue.defineComponent(
      (_, { slots }) =>
        () =>
          vue.h("div", slots.default?.()),
    ),
  },
  "#layers/ui/app/lib/crash": crash,
  "#layers/ui/app/lib/dates": { atTime: () => "" },
  "#layers/ui/app/lib/names": { nameAt: (address: string) => address },
});

let app: vue.App;
afterEach(() => app.unmount());

it("leaves a line for each message that cannot be drawn, and announces none", async () => {
  const items = vue.reactive([
    { id: "a", body: "habari" },
    { id: "b", body: null as string | null },
    { id: "c", body: "nzuri" },
  ]);
  const escaped = vi.fn();
  const root = document.createElement("div");
  app = vue.createApp(() => vue.h(TimelineGroup, { run: { sender: "", at: "", items } }));
  app.config.errorHandler = escaped;
  app.config.warnHandler = () => {};
  app.mount(root);
  await settled();
  const rows = () => [...root.querySelectorAll("p")].map((row) => row.textContent?.trim());
  expect(rows()).toEqual(["HABARI", "crash.message", "NZURI"]);
  expect(root.querySelector("#message-b[data-message-id=b]")).not.toBeNull();
  expect(root.querySelector("[role], [aria-live]")).toBeNull();

  // One that was drawn, and cannot be as it is now.
  items[2]!.body = null;
  await settled();
  expect(rows()).toEqual(["HABARI", "crash.message", "crash.message"]);
  expect(escaped).not.toHaveBeenCalled();
});
