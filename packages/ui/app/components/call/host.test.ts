// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import { compileComponent } from "../../lib/testing/compile";

/*
 * What says on the page that somebody is on the way into a call. The ring is
 * gone the moment it is answered, and the call is there only later.
 */

const joining = vue.ref(false);
const waitingIn = vue.ref<{ outcome: string } | null>(null);
let app: vue.App;
const marked = () => document.querySelector("[data-call-joining]") !== null;

beforeEach(() => {
  vi.stubGlobal("computed", vue.computed);
  vi.stubGlobal("useRemoteControl", () => {});
  vi.stubGlobal("useLiveConnection", () => ({ signal: () => {} }));
  vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key }));
  vi.stubGlobal("useCall", () => ({
    joined: vue.ref(false),
    roomId: vue.ref(null),
    joining,
    waitingIn,
    incoming: vue.ref([]),
    recordingNotice: vue.ref(null),
    setSignaller: () => {},
  }));
  app = vue.createApp(
    compileComponent(join(import.meta.dirname, "CallHost.vue"), {
      "lucide-vue-next": {},
      "#layers/ui/app/components/ui/button": {},
    }),
  );
  app.component(
    "CrashGuard",
    vue.defineComponent(
      (_, { slots }) =>
        () =>
          slots.default?.(),
    ),
  );
  for (const name of ["CallIncoming", "CallRecordingNotice", "CallWindow"])
    app.component(name, () => null);
  app.mount(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  app.unmount();
  vi.unstubAllGlobals();
});

describe("on the way into a call", () => {
  it("is marked while joining", async () => {
    expect(marked()).toBe(false);
    joining.value = true;
    await vue.nextTick();
    expect(marked()).toBe(true);
    joining.value = false;
    await vue.nextTick();
    expect(marked()).toBe(false);
  });

  it("is marked while waiting to be let in, until turned away", async () => {
    waitingIn.value = { outcome: "waiting" };
    await vue.nextTick();
    expect(marked()).toBe(true);
    waitingIn.value = { outcome: "turned-away" };
    await vue.nextTick();
    expect(marked()).toBe(false);
  });
});
