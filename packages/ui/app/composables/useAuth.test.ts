// @vitest-environment jsdom
import type { Message } from "@baraza/types";
import { ApiError } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, readonly, ref } from "vue";

import { draftsKey, unstored } from "#layers/ui/app/lib/drafts-key";

import { useLastSeen } from "./useLastSeen";

/*
 * Whose words are kept on the device, across sessions that end by themselves
 * and people who share a browser.
 */

let answer: { id: string; address: string } | { status: string } | ApiError | TypeError;
// What /api/me says when it takes its time.
let late: Promise<{ id: string; address: string }> | null = null;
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
    if (late) return late;
    if (answer instanceof Error) throw answer;
    return answer;
  },
  post: async () => ({ user: answer }),
}));

const { useAuth } = await import("./useAuth");

const refused = (code: "unauthenticated" | "rate-limited" | "internal", status: number) =>
  new ApiError({ code, message: code } as ConstructorParameters<typeof ApiError>[0], status);
const amina = { id: "amina", address: "@amina@hapa.example" };
const juma = { id: "juma", address: "@juma@hapa.example" };
const drafts = (who: { address: string }) => localStorage.getItem(`baraza.drafts/${who.address}`);
const written = '{"room":"half a thought"}';
const kept = () => [
  useLastSeen().of("room") !== null,
  localStorage.getItem("baraza-palette") !== null,
];

beforeEach(async () => {
  states.clear();
  localStorage.clear();
  answer = amina;
  await useAuth().refresh();
  useLastSeen().keep("room", [{ id: "$a", type: "message.sent", content: {} } as Message]);
  localStorage.setItem(`baraza.drafts/${amina.address}`, written);
  localStorage.setItem("baraza-palette", "congrator");
  localStorage.setItem("baraza-theme", "dark");
});

describe("what is kept on the device", () => {
  it("goes when the session has ended by itself", async () => {
    answer = refused("unauthenticated", 401);
    await useAuth().refresh();
    expect(useAuth().user.value).toBeNull();
    expect(kept()).toEqual([false, false]);
  });

  it("goes when somebody else signs in", async () => {
    answer = juma;
    await useAuth().signIn({ username: "juma", password: "a" });
    expect(kept()).toEqual([false, false]);
  });

  it("goes on signing out", async () => {
    await useAuth().signOut();
    expect(kept()).toEqual([false, false]);
    // Light or dark belongs to the room, not to the person.
    expect(localStorage.getItem("baraza-theme")).toBe("dark");
  });

  it.each([
    ["is asked to wait", refused("rate-limited", 429)],
    ["fails", refused("internal", 503)],
    ["cannot be reached", new TypeError("Failed to fetch")],
  ])("stays, and so does the person, when the server %s", async (_, cause) => {
    answer = cause;
    states.clear();
    await useAuth().refresh();
    expect(useAuth().user.value).toEqual(amina);
    expect(kept()).toEqual([true, true]);
  });

  it("stays when the same person comes back", async () => {
    await useAuth().refresh();
    expect(kept()).toEqual([true, true]);
  });

  it("is not what somebody else is given, whose session was asked about before", async () => {
    for (const come of ["answer", "refusal"] as const) {
      let say = (_: typeof amina) => {};
      let refuse = (_: ApiError) => {};
      late = new Promise((resolve, reject) => ((say = resolve), (refuse = reject)));
      const asking = useAuth().refresh();
      late = null;
      answer = juma;
      await useAuth().signIn({ username: "juma", password: "a" });
      if (come === "answer") say(amina);
      else refuse(refused("unauthenticated", 401));
      await asking;
      expect(useAuth().user.value).toEqual(juma);
      expect(useAuth().ready.value).toBe(true);
    }
  });

  it("stays gone when an answer comes after signing out", async () => {
    let say = (_: typeof amina) => {};
    late = new Promise((resolve) => (say = resolve));
    const asking = useAuth().refresh();
    late = null;
    await useAuth().signOut();
    say(amina);
    await asking;
    expect(useAuth().user.value).toBeNull();
  });

  it("is not changed by something that answers and names nobody", async () => {
    answer = { status: "ok" };
    await useAuth().refresh("somebody-else@hapa.example");
    expect(useAuth().user.value).toBeNull();
    await useAuth().refresh(amina.address);
    expect(useAuth().user.value).toEqual(amina);
  });

  it("is shown out of reach only to whoever the session was given to", async () => {
    answer = new TypeError("Failed to fetch");
    await useAuth().refresh(amina.address);
    expect(useAuth().user.value).toEqual(amina);
    await useAuth().refresh(juma.address);
    expect(useAuth().user.value).toBeNull();
    expect(kept()).toEqual([true, true]);
  });
});

/*
 * Unlike what was read, what was written is the only copy. It stays for the
 * person who wrote it, whoever else is here in between, until they sign out.
 */
describe("what somebody was writing", () => {
  it("stays when their session has ended by itself", async () => {
    answer = refused("unauthenticated", 401);
    await useAuth().refresh();
    expect(drafts(amina)).toBe(written);
  });

  it("stays when somebody else signs in, and when they sign out again", async () => {
    answer = juma;
    await useAuth().signIn({ username: "juma", password: "a" });
    localStorage.setItem(`baraza.drafts/${juma.address}`, written);
    await useAuth().signOut();
    expect([drafts(amina), drafts(juma)]).toEqual([written, null]);
  });

  it("goes when they sign out themselves", async () => {
    await useAuth().signOut();
    expect(drafts(amina)).toBeNull();
  });

  it("is said to be over when they sign out, and not when a session ends", async () => {
    const heard: unknown[] = [];
    const hear = (event: Event) => heard.push((event as CustomEvent).detail);
    window.addEventListener("baraza:signed-out", hear);
    answer = refused("unauthenticated", 401);
    await useAuth().refresh();
    expect(heard).toEqual([]);

    answer = amina;
    await useAuth().refresh();
    await useAuth().signOut();
    window.removeEventListener("baraza:signed-out", hear);
    expect(heard).toEqual([amina.id]);
  });
});

describe("what was being written before a change of username", () => {
  it("is found under the new one", async () => {
    answer = { ...amina, address: "@amina-juma@hapa.example" };
    await useAuth().refresh();
    expect([drafts(amina), drafts(answer)]).toEqual([null, written]);
  });

  it("is found with what waited to be sent, which would otherwise be nobody's", async () => {
    const waiting = { clientToken: "t1", roomId: "room", author: amina.address };
    localStorage.setItem("baraza.outbox", JSON.stringify([waiting]));
    answer = { ...amina, address: "@amina-juma@hapa.example" };
    await useAuth().refresh();
    const now = [{ ...waiting, author: answer.address }];
    expect(JSON.parse(localStorage.getItem("baraza.outbox")!)).toEqual(now);
  });
});

describe("what was being written, brought together", () => {
  const renamed = { ...amina, address: "@amina-juma@hapa.example" };
  const older = '{"room":"old","hall":"about the hall"}';
  const both = { room: "half a thought", hall: "about the hall" };

  it("keeps what either had, and the newer of two", async () => {
    localStorage.setItem("baraza.drafts", older);
    await useAuth().refresh();
    expect(JSON.parse(drafts(amina)!)).toEqual(both);
  });

  it("does so on a change of username", async () => {
    localStorage.setItem(`baraza.drafts/${amina.address}`, older);
    localStorage.setItem(`baraza.drafts/${renamed.address}`, written);
    answer = renamed;
    await useAuth().refresh();
    expect([drafts(amina), JSON.parse(drafts(renamed)!)]).toEqual([null, both]);
  });

  it("brings those the device had no room for", async () => {
    unstored.set(draftsKey(amina.address), both);
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    answer = renamed;
    await useAuth().refresh();
    full.mockRestore();
    expect(unstored.get(draftsKey(renamed.address))).toEqual(both);
    unstored.clear();
  });
});

describe("what was being written by nobody knows whom", () => {
  it.each([
    ["the person here signs out", async () => useAuth().signOut()],
    [
      "somebody else signs in",
      async () => {
        answer = juma;
        await useAuth().signIn({ username: "juma", password: "a" });
      },
    ],
  ])("goes when %s", async (_, then) => {
    localStorage.setItem("baraza.drafts", written);
    await then();
    expect([localStorage.getItem("baraza.drafts"), drafts(juma)]).toEqual([null, null]);
  });
});

describe("what was being written before it was kept by person", () => {
  beforeEach(() => {
    localStorage.removeItem(`baraza.drafts/${amina.address}`);
    localStorage.setItem("baraza.drafts", written);
  });

  it.each([
    ["is still signed in", amina],
    ["cannot reach the server", new TypeError("Failed to fetch")],
    ["has been signed out since", refused("unauthenticated", 401)],
    ["has made room for somebody else", juma],
  ])("goes to the person who was here, who %s", async (_, next) => {
    answer = next;
    await useAuth().refresh();
    expect([drafts(amina), drafts(juma)]).toEqual([written, null]);
    expect(localStorage.getItem("baraza.drafts")).toBeNull();
  });
});
