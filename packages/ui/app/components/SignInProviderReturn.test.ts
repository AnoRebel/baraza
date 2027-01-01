// @vitest-environment jsdom
import { join } from "node:path";

import * as form from "@tanstack/vue-form";
import * as icons from "lucide-vue-next";
import * as valibot from "valibot";
import * as vue from "vue";
import { expect, it, vi } from "vitest";

import * as types from "@baraza/types";
import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";

for (const name of ["ref", "computed"] as const) vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key, $ts: (key: string) => key }));
vi.stubGlobal("invitationRefusal", () => undefined);

const slot = vue.defineComponent({
  setup:
    (_, { slots }) =>
    () =>
      slots.default?.({ id: "x", invalid: false, describedBy: "" }),
});
const button = vue.defineComponent({
  setup:
    (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
});
const input = vue.defineComponent({
  props: ["modelValue"],
  emits: ["update:modelValue"],
  setup:
    (props, { emit }) =>
    () =>
      vue.h("input", {
        value: props.modelValue,
        onInput: (event: Event) =>
          emit("update:modelValue", (event.target as HTMLInputElement).value),
      }),
});
const ui = "#layers/ui/app/components/ui";

function show(status: types.OAuthStatus, answer: (reply: types.OAuthReply) => unknown) {
  const done = vi.fn();
  const component = compileComponent(join(import.meta.dirname, "SignInProviderReturn.vue"), {
    "@tanstack/vue-form": form,
    "@baraza/types": types,
    "lucide-vue-next": icons,
    valibot,
    [`${ui}/button`]: { Button: button },
    [`${ui}/field`]: { Field: slot },
    [`${ui}/input`]: { Input: input },
    [`${ui}/spinner`]: { Spinner: button },
  });
  const { root } = showComponent(component, { result: { status }, answer, onDone: done });
  const find = (what: string) => root.querySelector<HTMLInputElement>(what)!;
  async function send(text: string) {
    find("input").value = text;
    find("input").dispatchEvent(new Event("input"));
    find("form").dispatchEvent(new Event("submit"));
    await settled();
    await settled();
  }
  return { root, done, find, send };
}

it("asks again after a wrong password, and goes on with the right one", async () => {
  const done = { status: "linked" };
  const answer = vi
    .fn()
    .mockRejectedValueOnce(
      new types.ApiError({ code: "unauthenticated", message: "the password is incorrect" }, 401),
    )
    .mockResolvedValueOnce(done);
  const page = show("link-offered", answer);

  await page.send("a guess");
  expect(page.find("[role=alert]").textContent!.trim()).toBe("the password is incorrect");
  expect(page.done).not.toHaveBeenCalled();

  await page.send("the password");
  expect(answer.mock.calls).toEqual([
    [{ accept: true, password: "a guess" }],
    [{ accept: true, password: "the password" }],
  ]);
  expect(page.done).toHaveBeenCalledWith(done);
});

it("asks for a name where one question leads to the other", async () => {
  const answer = vi
    .fn()
    .mockResolvedValueOnce({ status: "new-account" })
    .mockResolvedValueOnce({ status: "signed-in" });
  const page = show("link-offered", answer);

  [...page.root.querySelectorAll("button")].at(-1)!.click();
  await settled();
  expect(answer).toHaveBeenLastCalledWith({ accept: false });
  expect(page.done).not.toHaveBeenCalled();
  expect(page.root.textContent).toContain("auth.chooseUsername");

  await page.send("amina");
  expect(answer).toHaveBeenLastCalledWith({ username: "amina", displayName: "" });
  expect(page.done).toHaveBeenCalledTimes(1);
});

it("says so where it came to nothing", () => {
  expect(show("expired", vi.fn()).find("[role=status]").textContent!.trim()).toBe(
    "auth.oauthExpired",
  );
});

it("goes back to the beginning once the time to answer is up", async () => {
  const gone = new types.ApiError(
    { code: "invalid", reason: "sign_in_unknown", message: "this sign-in has expired" },
    400,
  );
  const page = show("new-account", vi.fn().mockRejectedValue(gone));
  await page.send("amina");
  expect(page.find("[role=status]").textContent!.trim()).toBe("auth.oauthExpired");
  expect(page.find("form")).toBeNull();
});
