// @vitest-environment jsdom
import { join } from "node:path";

import * as form from "@tanstack/vue-form";
import { flushPromises, mount } from "@vue/test-utils";
import * as valibot from "valibot";
import * as vue from "vue";
import { beforeEach, expect, it, vi } from "vitest";

import * as types from "@baraza/types";
import { createWailsTransport } from "~/lib/transport";
import { compileComponent } from "#layers/ui/app/lib/testing/compile";

/*
 * What the sign-in page says of staying signed in, whichever way somebody signs
 * in. Keeping the session is Go's, and nothing here ever has one.
 */

const last = { held: false, who: "" };
const go = {
  here: { ...last },
  // What the keychain says once it is unlocked.
  unlocked: Promise.resolve({ ...last }),
  recalled: { username: "", keep: false },
  storage: "keychain",
  said: [] as unknown[][],
};
const Service = {
  CurrentServer: async () => "https://a.example",
  SessionHere: (patiently: boolean) => (patiently ? go.unlocked : Promise.resolve(go.here)),
  Recall: async () => go.recalled,
  CredentialStorage: async () => go.storage,
  SignInThrough: vi.fn(),
  AnswerProvider: vi.fn(),
  CancelProvider: vi.fn(async () => {}),
  KeepSignedIn: async (keep: boolean) => void go.said.push(["keep", keep]),
};

const signedIn = vue.ref(false);
// Whether the server agrees that the session is somebody's.
let agrees = true;
const refresh = vi.fn(async (_who?: string) => void (signedIn.value = agrees));
const signIn = vi.fn();
const push = vi.fn();

for (const name of ["ref", "onMounted", "onBeforeUnmount"] as const) vi.stubGlobal(name, vue[name]);
vi.stubGlobal("definePageMeta", () => {});
vi.stubGlobal("useHead", () => {});
vi.stubGlobal("useI18n", () => ({
  $t: (key: string) => key,
  $ts: (key: string) => key,
  $localeRoute: (to: unknown) => to,
}));
vi.stubGlobal("useRouter", () => ({
  push,
  replace: vi.fn(),
  currentRoute: vue.ref({ query: {} }),
}));
vi.stubGlobal("invitationRefusal", () => undefined);
vi.stubGlobal("useRecovery", () => ({ available: vue.ref(false) }));
vi.stubGlobal("useAuth", () => ({
  signIn,
  signedIn,
  refresh,
  setupStatus: async () => ({ setupRequired: false }),
}));

const field = (type: string) =>
  vue.defineComponent({
    props: ["modelValue"],
    emits: ["update:modelValue"],
    setup:
      (props, { emit, attrs }) =>
      () =>
        vue.h("input", {
          type,
          ...attrs,
          value: props.modelValue,
          checked: props.modelValue,
          onInput: (event: Event) =>
            type === "text" && emit("update:modelValue", (event.target as HTMLInputElement).value),
          onChange: (event: Event) =>
            type === "checkbox" &&
            emit("update:modelValue", (event.target as HTMLInputElement).checked),
        }),
  });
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
const nothing = vue.defineComponent({ setup: () => () => null });
const passkey = vue.defineComponent({
  emits: ["done", "update:busy"],
  setup:
    (_, { emit }) =>
    () =>
      vue.h("i", {
        id: "passkey",
        onClick: () => emit("done"),
        onFocus: () => emit("update:busy", true),
      }),
});
const providers = vue.defineComponent({
  emits: ["choose"],
  setup:
    (_, { emit }) =>
    () =>
      vue.h("i", { id: "provider", onClick: () => emit("choose", "github") }),
});
const question = vue.defineComponent({
  props: ["result", "answer"],
  emits: ["done", "cancel"],
  setup: (props) => () => vue.h("i", { id: "question" }, props.result.status),
});
const ui = "#layers/ui/app/components/ui";

async function open() {
  const page = mount(
    compileComponent(join(import.meta.dirname, "signin.vue"), {
      "@tanstack/vue-form": form,
      "@baraza/types": types,
      valibot,
      "#bindings/api": { Service },
      "~/lib/transport": { createWailsTransport },
      "#layers/ui/app/lib/return-address": { returnAddress: () => undefined },
      [`${ui}/button`]: { Button: button },
      [`${ui}/checkbox`]: { Checkbox: field("checkbox") },
      [`${ui}/field`]: { Field: slot },
      [`${ui}/input`]: { Input: field("text") },
      [`${ui}/spinner`]: { Spinner: nothing },
    }),
    {
      global: {
        components: {
          SignInWithPasskey: passkey,
          SignInProviders: providers,
          SignInProviderReturn: question,
          SecondFactorPrompt: nothing,
          RecoveryRequest: nothing,
          NuxtLink: slot,
        },
      },
    },
  );
  await flushPromises();
  return page;
}
type Page = Awaited<ReturnType<typeof open>>;
const box = (page: Page) => page.find<HTMLInputElement>("input[type=checkbox]");
const password = (page: Page) => page.find("input[autocomplete=current-password]");
const username = (page: Page) =>
  page.find<HTMLInputElement>("input[autocomplete=username]").element.value;

beforeEach(() => {
  go.here = { ...last };
  go.unlocked = Promise.resolve({ ...last });
  go.recalled = { username: "", keep: false };
  go.storage = "keychain";
  go.said = [];
  signedIn.value = false;
  agrees = true;
  for (const each of [refresh, signIn, push, Service.CancelProvider]) each.mockClear();
});

it("goes on without a question where somebody was kept signed in", async () => {
  go.here = { held: true, who: "asha@a.example" };
  await open();
  expect(refresh).toHaveBeenCalledWith("asha@a.example");
  expect(push).toHaveBeenCalledWith({ name: "index" });
});

it("asks again where the server says that it is over", async () => {
  go.here = { held: true, who: "asha@a.example" };
  go.recalled = { username: "asha", keep: true };
  agrees = false;
  const page = await open();
  expect(push).not.toHaveBeenCalled();
  expect(username(page)).toBe("asha");
  expect(box(page).element.checked).toBe(true);
});

it("goes on once the keychain is unlocked", async () => {
  let unlock = (_: typeof last) => {};
  go.unlocked = new Promise((resolve) => (unlock = resolve));
  const page = await open();
  expect(username(page)).toBe("");
  unlock({ held: true, who: "asha@a.example" });
  await flushPromises();
  expect(push).toHaveBeenCalledTimes(1);
});

it.each<[string, (page: Page) => Promise<unknown>]>([
  ["typed a password", (page) => password(page).setValue("a password")],
  [
    "sent the form",
    async (page) => {
      signIn.mockReturnValue(new Promise(() => {}));
      await page.find("input[autocomplete=username]").setValue("juma");
      await password(page).setValue("a password");
      await page.find("form").trigger("submit");
    },
  ],
  ["been asked for a passkey", (page) => page.find("#passkey").trigger("focus")],
])("does not go in over the head of somebody who has %s", async (_, begins) => {
  let unlock = (_: typeof last) => {};
  go.unlocked = new Promise((resolve) => (unlock = resolve));
  const page = await open();
  await begins(page);
  await flushPromises();
  unlock({ held: true, who: "asha@a.example" });
  await flushPromises();
  expect(refresh).not.toHaveBeenCalled();
  expect(push).not.toHaveBeenCalled();
  expect(page.find("form").exists()).toBe(true);
});

it("has no form to send while it goes in, and has it back if it could not", async () => {
  let unlock = (_: typeof last) => {};
  let answer = () => {};
  go.unlocked = new Promise((resolve) => (unlock = resolve));
  refresh.mockImplementationOnce(
    () => new Promise<undefined>((resolve) => (answer = () => resolve(undefined))),
  );
  const page = await open();
  await page.find("input[autocomplete=username]").setValue("asha");
  unlock({ held: true, who: "asha@a.example" });
  await flushPromises();
  expect(page.find("form").exists()).toBe(false);
  answer();
  await flushPromises();
  expect(push).not.toHaveBeenCalled();
  expect(username(page)).toBe("asha");
});

it("says what is chosen as it is chosen, so that it holds for every way in", async () => {
  const page = await open();
  expect(box(page).element.checked).toBe(false);
  await box(page).setValue(true);
  expect(go.said).toEqual([["keep", true]]);
  await page.find("#passkey").trigger("click");
  await flushPromises();
  expect(push).toHaveBeenCalledTimes(1);

  await box(page).setValue(false);
  expect(go.said).toEqual([
    ["keep", true],
    ["keep", false],
  ]);
});

it("hands no password to anything but the server", async () => {
  signIn.mockResolvedValue({ user: {} });
  go.recalled = { username: "asha", keep: true };
  const page = await open();
  await page.find("input[autocomplete=current-password]").setValue("a password");
  await page.find("form").trigger("submit");
  await flushPromises();
  expect(signIn).toHaveBeenCalledWith({ username: "asha", password: "a password" });
  expect(push).toHaveBeenCalledTimes(1);
  expect(JSON.stringify(go.said)).not.toContain("a password");
});

it("offers nothing where there is no keychain", async () => {
  go.storage = "none";
  expect(box(await open()).exists()).toBe(false);
});

/** Chooses a provider, which Go answers with this. */
async function through(answer: Promise<unknown>) {
  Service.SignInThrough.mockReturnValue(answer);
  const page = await open();
  await page.find("#provider").trigger("click");
  await flushPromises();
  return page;
}
const said = (status: string) => Promise.resolve({ ok: true, status: 200, body: { status } });

it("waits for the browser, and may be told not to", async () => {
  let answer = (_: unknown) => {};
  const page = await through(new Promise((resolve) => (answer = resolve)));
  expect(Service.SignInThrough).toHaveBeenCalledWith("github", "");
  expect(page.text()).toContain("desktop.signin.waitingForBrowser");

  await page
    .findAll("button")
    .find((each) => each.text() === "action.cancel")!
    .trigger("click");
  expect(Service.CancelProvider).toHaveBeenCalledTimes(1);
  answer(await said("cancelled"));
  await flushPromises();
  expect(page.text()).not.toContain("desktop.signin.waitingForBrowser");
  expect(page.find("[role=alert]").exists()).toBe(false);
  expect(push).not.toHaveBeenCalled();
});

it("goes in once the browser is back", async () => {
  await through(said("signed-in"));
  expect(refresh).toHaveBeenCalledTimes(1);
  expect(push).toHaveBeenCalledWith({ name: "index" });
});

it.each([
  ["server-too-old", "desktop.signin.serverTooOld"],
  ["no-browser", "desktop.signin.couldNotOpenBrowser"],
])("says why it did not happen: %s", async (status, words) => {
  const page = await through(said(status));
  expect(page.find("[role=alert]").text()).toBe(words);
});

it("gives the server's own word for a refusal", async () => {
  const page = await through(
    Promise.resolve({ ok: false, status: 403, body: { message: "this account is suspended" } }),
  );
  expect(page.find("[role=alert]").text()).toBe("this account is suspended");
});

it("asks what the server asks, and sends the answer through Go", async () => {
  const page = await through(said("link-offered"));
  const asked = page.findComponent(question);
  expect(asked.text()).toBe("link-offered");

  Service.AnswerProvider.mockReturnValue(said("linked"));
  const reply = { accept: true, password: "a password" };
  expect(await asked.props("answer")(reply)).toEqual({ status: "linked" });
  expect(Service.AnswerProvider).toHaveBeenCalledWith(reply);
  asked.vm.$emit("done", { status: "linked" });
  await flushPromises();
  expect(push).toHaveBeenCalledTimes(1);
});

it("stops waiting when the page is left", async () => {
  const page = await through(new Promise(() => {}));
  page.unmount();
  expect(Service.CancelProvider).toHaveBeenCalledTimes(1);
});
