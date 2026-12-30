import type { NotificationPreferences } from "@baraza/types";
import { beforeEach, expect, it, vi } from "vitest";
import { nextTick, ref, watch } from "vue";

/* Go raises the notifications, and is told who is here and what they want to hear of. */

const go = vi.hoisted(() => ({
  SignedInAs: vi.fn(async () => {}),
  SignedOut: vi.fn(async () => {}),
  UseBannerWords: vi.fn(async () => {}),
  UseChoices: vi.fn(async () => {}),
}));
vi.mock("#bindings/api", () => ({ Service: go }));
vi.mock("#bindings/notify", () => ({ Service: { UseWords: async () => {} } }));

const first = (): NotificationPreferences => ({
  default: { level: "mentions", muted: false },
  rooms: {},
});
const muted = (room: string): NotificationPreferences => ({
  ...first(),
  rooms: { [room]: { level: "all", muted: true } },
});
const user = ref<{ id: string; address: string } | null>(null);
const preferences = ref(first());
vi.stubGlobal("defineNuxtPlugin", (plugin: unknown) => plugin);
vi.stubGlobal("watch", watch);
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useBannerPrivacy", () => ({ refresh: async () => {} }));
vi.stubGlobal("useNotificationPreferences", () => ({ preferences }));
vi.stubGlobal("useI18n", () => ({ $ts: (key: string) => key, $getLocale: () => "en" }));

const asha = { id: "1", address: "asha@one.test" };

beforeEach(() => vi.clearAllMocks());

it("passes on what somebody wants to hear of, and each change of it", async () => {
  const plugin = (await import("./identity.client")).default as unknown as { setup(): void };
  plugin.setup();
  expect(go.UseChoices).not.toHaveBeenCalled();

  user.value = asha;
  await nextTick();
  expect(go.UseChoices).toHaveBeenLastCalledWith(asha.address, first());

  preferences.value = muted("r1");
  await nextTick();
  expect(go.UseChoices).toHaveBeenLastCalledWith(asha.address, muted("r1"));

  // The same person under a new username, for whom nothing else changed.
  user.value = { id: "1", address: "asha.m@one.test" };
  await nextTick();
  expect(go.UseChoices).toHaveBeenLastCalledWith("asha.m@one.test", muted("r1"));

  // Nobody's, and not the next one's.
  go.UseChoices.mockClear();
  user.value = null;
  await nextTick();
  expect(go.UseChoices).not.toHaveBeenCalled();
  user.value = { id: "2", address: "juma@two.test" };
  await nextTick();
  expect(go.UseChoices.mock.calls).toEqual([["juma@two.test", first()]]);
});
