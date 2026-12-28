// @vitest-environment jsdom
import { join } from "node:path";

import { mount } from "@vue/test-utils";
import * as vue from "vue";
import { expect, it, vi } from "vitest";

import en from "../../../../../packages/ui/locales/en.json";
import { compileComponent } from "#layers/ui/app/lib/testing/compile";

vi.stubGlobal("computed", vue.computed);
vi.stubGlobal("useI18n", () => ({
  $ts: (key: string, values: Record<string, string> = {}) =>
    String(
      key.split(".").reduce<unknown>((at, part) => (at as Record<string, unknown>)[part], en),
    ).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!),
}));

const ConfirmDialog = vue.defineComponent({
  props: ["title", "detail", "outcome", "confirmLabel", "harmless"],
  setup: (props) => () =>
    [
      props.title,
      props.detail,
      ...props.outcome,
      props.harmless ? props.confirmLabel : `${props.confirmLabel}!`,
    ]
      .filter(Boolean)
      .join(" | "),
});
const target = { server: "https://b.example", room: "r1", who: "me@b.example" };
const said = (why: string | undefined, losing: string[], who?: string) =>
  mount(compileComponent(join(import.meta.dirname, "LeavingQuestion.vue")), {
    props: { question: { target: { ...target, who: who ?? target.who }, why, losing } } as never,
    global: { components: { ConfirmDialog } },
  }).text();

it("says what stands in the way, and what going would cost", () => {
  expect(said(undefined, ["inCall"])).toBe(
    "Open the other baraza? | You are in a call. You will leave it. | Open it!",
  );
  expect(said("signedOut", ["filesNotSent"])).toBe(
    "You are not signed in there any more | Sign in to b.example as me@b.example to open this conversation. | The files you picked have not been sent. You will have to pick them again. | Sign in!",
  );
  expect(said("signedOut", [], "")).toBe(
    "You are not signed in there any more | Sign in to b.example to open this conversation. | Sign in",
  );
  // Asking again goes nowhere yet, so nothing is lost by it.
  expect(said("unreachable", ["inCall"])).toBe(
    "That baraza cannot be reached | b.example did not answer. Nothing has changed here. | Try again",
  );
  expect(said("unknown", ["inCall"])).toBe(
    "That baraza is not on your list | Add b.example to your list to open this conversation. | You are in a call. You will leave it. | See the list!",
  );
});
