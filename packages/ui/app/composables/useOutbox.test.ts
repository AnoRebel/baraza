// @vitest-environment jsdom
import { expect, it, vi } from "vitest";
import { computed, ref } from "vue";

import { useOutbox } from "./useOutbox";

const user = ref({ address: "@amina@hapa.example" });
vi.stubGlobal("computed", computed);
vi.stubGlobal("useState", (_: string, init: () => unknown) => ref(init()));
vi.stubGlobal("useAuth", () => ({ user }));

// It may only be known not to have gone once somebody else is signed in.
it("holds a message for whoever wrote it", () => {
  const outbox = useOutbox();
  const author = user.value.address;
  user.value = { address: "@juma@pale.example" };
  const message = { clientToken: "t1", roomId: "room", body: "Karibu", attachmentIds: [], author };
  expect(outbox.holdIfUnsent(message, new TypeError("Failed to fetch"))).toBe(true);
  expect(outbox.waitingIn("room")).toEqual([]);
  user.value = { address: author };
  expect(outbox.waitingIn("room")).toHaveLength(1);
});
