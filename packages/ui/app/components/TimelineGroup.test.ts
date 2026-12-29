// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, expect, it, vi } from "vitest";
import * as vue from "vue";

import * as crash from "../lib/crash";
import { compileComponent, settled } from "../lib/testing/compile";

/* A message that cannot be drawn leaves a line, and every other its place. */

for (const name of ["h", "nextTick", "onErrorCaptured", "ref", "shallowRef"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key, $ts: (key: string) => key }));
vi.spyOn(console, "error").mockImplementation(() => {});

/** Fails in a part of itself, as a link's card or a file would. */
const Card = vue.defineComponent({
  props: ["words"],
  setup: (props) => () => vue.h("b", (props.words as string).toUpperCase()),
});
/** Whether what is not in its words cannot be drawn. */
const broken = vue.ref(false);
const TimelineMessage = vue.defineComponent({
  props: ["message"],
  setup: (props) => () => {
    if (broken.value) throw new Error("drawing");
    return vue.h("p", [vue.h(Card, { words: props.message.body })]);
  },
});
const TimelineGroup = compileComponent(join(import.meta.dirname, "TimelineGroup.vue"), {
  "#layers/ui/app/components/TimelineMessage.vue": TimelineMessage,
  "#layers/ui/app/components/ui/avatar": {
    Avatar: ({ name }: { name: string }) => vue.h("i", name.slice(0, 1)),
  },
  "#layers/ui/app/components/ui/message": {
    MessageGroup: vue.defineComponent(
      (_, { slots }) =>
        () =>
          vue.h("div", slots.default?.()),
    ),
  },
  "#layers/ui/app/lib/crash": crash,
  "#layers/ui/app/lib/dates": { atTime: () => "" },
  "#layers/ui/app/lib/names": { nameAt: (address: string) => address.split("@")[0] },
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

function show(run: Record<string, unknown>, reactions?: unknown) {
  const root = document.createElement("div");
  const escaped = vi.fn();
  app = vue.createApp(() => vue.h(TimelineGroup, { run, reactions }));
  app.config.errorHandler = escaped;
  app.config.warnHandler = () => {};
  app.mount(root);
  return { root, escaped };
}

it("tries a message again when it is not what it was", async () => {
  const items = vue.reactive([{ id: "a", body: null as string | null, removed: false }]);
  const { root } = show({ sender: "", at: "", items });
  await settled();
  expect(root.textContent).toContain("crash.message");

  // The same again, as every event makes the messages anew.
  items[0] = { ...items[0]! };
  await settled();
  expect(root.textContent).toContain("crash.message");
  items[0] = { id: "a", body: "habari", removed: false };
  await settled();
  expect(root.textContent).toContain("HABARI");
});

it("tries a message again when its files or its reactions are not what they were", async () => {
  const given = vue.reactive<Record<string, { emoji: string }[]>>({});
  const items = vue.reactive([{ id: "a", body: "habari", attachments: [{ id: "f" }] }]);
  broken.value = true;
  const { root } = show(
    { sender: "", at: "", items },
    { forEvent: (id: string) => given[id] ?? [] },
  );
  await settled();
  expect(root.textContent).toContain("crash.message");
  broken.value = false;
  given.a = [{ emoji: "👍" }];
  await settled();
  expect(root.textContent).toContain("HABARI");

  broken.value = true;
  await settled();
  expect(root.textContent).toContain("crash.message");
  broken.value = false;
  items[0]!.attachments = [];
  await settled();
  expect(root.textContent).toContain("HABARI");
});

it("keeps the messages of somebody whose name cannot be shown", async () => {
  const items = [{ id: "a", body: "habari", content: { via: { name: 7 } } }];
  const { root, escaped } = show({ sender: "amina@here", at: "", items });
  await settled();
  expect(root.textContent).toContain("HABARI");
  expect(root.textContent).toContain("amina@here");
  expect(escaped).not.toHaveBeenCalled();
});
