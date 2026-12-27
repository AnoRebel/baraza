// @vitest-environment jsdom
import type { Message } from "@baraza/types";
import { ApiError } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, readonly, ref } from "vue";

import { useLastSeen } from "./useLastSeen";

/*
 * Whose words are kept on the device, across sessions that end by themselves
 * and people who share a browser.
 */

let answer: { id: string } | ApiError | TypeError;
const states = new Map<string, unknown>();

vi.stubGlobal("computed", computed);
vi.stubGlobal("readonly", readonly);
vi.stubGlobal("useState", (key: string, init: () => unknown) => {
  if (!states.has(key)) states.set(key, ref(init()));
  return states.get(key);
});
vi.stubGlobal("useApi", () => ({
  async get(path: string) {
    if (path !== "/api/me") return { permissions: [] };
    if (answer instanceof Error) throw answer;
    return answer;
  },
  post: async () => ({ user: answer }),
}));

const { useAuth } = await import("./useAuth");

const refused = (code: "unauthenticated" | "rate-limited" | "internal", status: number) =>
  new ApiError({ code, message: code } as ConstructorParameters<typeof ApiError>[0], status);
const kept = () => [
  useLastSeen().of("room") !== null,
  localStorage.getItem("baraza.drafts") !== null,
  localStorage.getItem("baraza-palette") !== null,
];

beforeEach(async () => {
  states.clear();
  localStorage.clear();
  answer = { id: "amina" };
  await useAuth().refresh();
  useLastSeen().keep("room", [{ id: "$a", type: "message.sent", content: {} } as Message]);
  localStorage.setItem("baraza.drafts", "{}");
  localStorage.setItem("baraza-palette", "congrator");
  localStorage.setItem("baraza-theme", "dark");
});

describe("what is kept on the device", () => {
  it("goes when the session has ended by itself", async () => {
    answer = refused("unauthenticated", 401);
    await useAuth().refresh();
    expect(useAuth().user.value).toBeNull();
    expect(kept()).toEqual([false, false, false]);
  });

  it("goes when somebody else signs in", async () => {
    answer = { id: "juma" };
    await useAuth().signIn({ username: "juma", password: "a" });
    expect(kept()).toEqual([false, false, false]);
  });

  it("goes on signing out", async () => {
    await useAuth().signOut();
    expect(kept()).toEqual([false, false, false]);
    // Light or dark belongs to the room, not to the person.
    expect(localStorage.getItem("baraza-theme")).toBe("dark");
  });

  it("leaves the colours chosen by whoever is arriving", async () => {
    await useAuth().signOut();
    localStorage.setItem("baraza-palette", "congrator");
    await useAuth().signIn({ username: "amina", password: "a" });
    expect(localStorage.getItem("baraza-palette")).toBe("congrator");
  });

  it.each([
    ["is asked to wait", refused("rate-limited", 429)],
    ["fails", refused("internal", 503)],
    ["cannot be reached", new TypeError("Failed to fetch")],
  ])("stays, and so does the person, when the server %s", async (_, cause) => {
    answer = cause;
    states.clear();
    await useAuth().refresh();
    expect(useAuth().user.value).toEqual({ id: "amina" });
    expect(kept()).toEqual([true, true, true]);
  });

  it("stays when the same person comes back", async () => {
    await useAuth().refresh();
    expect(kept()).toEqual([true, true, true]);
  });
});
