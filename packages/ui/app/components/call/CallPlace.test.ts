// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as vue from "vue";

import { compileComponent, settled, showComponent } from "../../lib/testing/compile";

/* What stands where calls could not be loaded, which must not be in the way of
   what else is on the page, nor go while somebody is in a call. */

const room = vue.ref<string | null>(null);
const reload = vi.fn();
let guard: { away: boolean; onClose?: () => void };
let shown: ReturnType<typeof showComponent>;

beforeEach(() => {
  room.value = null;
  vi.stubGlobal("ref", vue.ref);
  vi.stubGlobal("useState", () => room);
  vi.stubGlobal("useI18n", () => ({ $t: (key: string) => key }));
  vi.stubGlobal("reloadNuxtApp", reload);
  shown = showComponent(
    compileComponent(join(import.meta.dirname, "CallPlace.vue"), {
      "lucide-vue-next": { PhoneOff: () => null },
      "#layers/ui/app/components/ui/button": {
        Button: (_: unknown, { slots }: vue.SetupContext) => vue.h("button", slots.default?.()),
      },
    }),
    { always: true },
    {
      CrashGuard: vue.defineComponent({
        props: ["away", "fetched", "onClose"],
        setup: (props, { slots }) => {
          guard = props as typeof guard;
          return () => slots.more?.();
        },
      }),
      LazyCallHost: () => null,
    },
  );
});
afterEach(() => {
  shown.close();
  vi.unstubAllGlobals();
});

it("can be put away until somebody is in a call, and then only left", async () => {
  expect(guard.away).toBe(false);
  guard.onClose!();
  await settled();
  expect(guard.away).toBe(true);
  room.value = "a room";
  await settled();
  expect(guard.away).toBe(false);
  expect(guard.onClose).toBeUndefined();
});

it("opens the page anew to leave where the call itself cannot be reached", async () => {
  room.value = "a room";
  await settled();
  // Nothing can be fetched from within a test.
  shown.root.querySelector("button")!.click();
  await vi.waitFor(() => expect(reload).toHaveBeenCalledOnce());
});
