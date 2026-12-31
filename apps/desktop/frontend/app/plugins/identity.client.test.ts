// @vitest-environment jsdom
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
const privacy = { refresh: vi.fn(async () => {}) };
vi.stubGlobal("useBannerPrivacy", () => privacy);
vi.stubGlobal("useNotificationPreferences", () => ({ preferences }));
vi.stubGlobal("useI18n", () => ({ $ts: (key: string) => key, $getLocale: () => "en" }));

const asha = { id: "1", address: "asha@one.test" };

beforeEach(() => vi.clearAllMocks());

it("passes on what somebody wants to hear of, and each change of it", async () => {
  const plugin = (await import("./identity.client")).default as unknown as { setup(): void };
  plugin.setup();
  expect(go.UseChoices).not.toHaveBeenCalled();
  // What stands for hidden words, and says how many were missed, before anybody
  // is here to have any.
  expect(go.UseBannerWords).toHaveBeenCalledWith(
    expect.objectContaining({
      hiddenMessage: "notification.privateBody",
      missed: "notification.reasons.grouped",
    }),
  );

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

  // Whether words are hidden is asked again with each connection: it may not
  // have been answered, and Go forgets it with each change of baraza.
  const settled = () => new Promise((resolve) => setTimeout(resolve));
  const connected = async () => {
    window.dispatchEvent(new Event("baraza:connected"));
    await settled();
  };
  await connected();
  privacy.refresh.mockClear();
  privacy.refresh.mockRejectedValueOnce(new Error("not reached"));
  await connected();
  await connected();
  expect(privacy.refresh).toHaveBeenCalledTimes(2);

  // Not while an answer is on its way, but for somebody else, who has their own.
  const answers: (() => void)[] = [];
  const slow = () => new Promise<void>((resolve) => answers.push(resolve));
  privacy.refresh.mockImplementationOnce(slow).mockImplementationOnce(slow);
  await connected();
  await connected();
  expect(privacy.refresh).toHaveBeenCalledTimes(3);
  user.value = asha;
  await nextTick();
  expect(privacy.refresh).toHaveBeenCalledTimes(4);
  // The last one's says nothing of theirs.
  answers[0]!();
  await connected();
  expect(privacy.refresh).toHaveBeenCalledTimes(4);
  answers[1]!();
  await settled();
  await connected();
  expect(privacy.refresh).toHaveBeenCalledTimes(5);

  user.value = null;
  await connected();
  expect(privacy.refresh).toHaveBeenCalledTimes(5);
});
