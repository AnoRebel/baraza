import { beforeEach, expect, it, vi } from "vitest";
import { type Ref, ref } from "vue";

import { useBannerPrivacy } from "./useBannerPrivacy";

/* Go keeps the words of messages back until it is told what somebody chose. */

const go = vi.hoisted(() => ({ KeepContentPrivate: vi.fn(async () => {}) }));
vi.mock("#bindings/api", () => ({ Service: go }));

const state = new Map<string, Ref<unknown>>();
vi.stubGlobal("useState", (key: string, first: () => unknown) => {
  if (!state.has(key)) state.set(key, ref(first()));
  return state.get(key);
});
const user = ref<{ address: string } | null>(null);
vi.stubGlobal("useAuth", () => ({ user }));
const api = { get: vi.fn(), put: vi.fn(async () => {}) };
vi.stubGlobal("useApi", () => api);

beforeEach(() => {
  vi.clearAllMocks();
  state.clear();
  user.value = { address: "asha@one.test" };
});

it("says what somebody chose once it is known, and nothing where it could not be read", async () => {
  const privacy = useBannerPrivacy();
  api.get.mockRejectedValueOnce(new Error("not reached"));
  await expect(privacy.refresh()).rejects.toThrow();
  expect(go.KeepContentPrivate).not.toHaveBeenCalled();

  api.get.mockResolvedValueOnce({ hide: false });
  await privacy.refresh();
  expect(go.KeepContentPrivate.mock.calls).toEqual([["asha@one.test", false]]);

  await privacy.set(true);
  expect(go.KeepContentPrivate).toHaveBeenLastCalledWith("asha@one.test", true);
  expect(privacy.hide.value).toBe(true);
});

it("does not take an answer for the next person's", async () => {
  const privacy = useBannerPrivacy();
  let answer = (_: { hide: boolean }) => {};
  api.get.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
  const asked = privacy.refresh();
  user.value = { address: "juma@two.test" };
  answer({ hide: false });
  await asked;
  expect(go.KeepContentPrivate).not.toHaveBeenCalled();
});

it("does not take an answer that is older than what was chosen since", async () => {
  const privacy = useBannerPrivacy();
  let answer = (_: { hide: boolean }) => {};
  api.get.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
  const asked = privacy.refresh();
  // As the settings do it, which use this for themselves.
  await useBannerPrivacy().set(true);
  answer({ hide: false });
  await asked;
  expect(go.KeepContentPrivate.mock.calls).toEqual([["asha@one.test", true]]);
  expect(privacy.hide.value).toBe(true);
});
