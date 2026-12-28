import * as vue from "vue";
import { beforeEach, expect, it, vi } from "vitest";

import { useAnotherBaraza } from "./useAnotherBaraza";

/* A page of another baraza, reached from a code somebody scanned. */

const servers = vue.ref([{ url: "https://a.example", current: true }]);
const user = vue.ref<unknown>(null);
const add = vi.fn(async (_: string): Promise<{ message: string } | null> => null);
const push = vi.fn(async (_: unknown) => {});
let losing: string[] = [];
let signedInThere = false;

vi.stubGlobal("useServers", () => ({ servers, add, refresh: async () => {} }));
vi.stubGlobal("useAuth", () => ({
  user,
  refresh: async () => (user.value = signedInThere ? { username: "neema" } : null),
}));
vi.stubGlobal("useUnfinished", () => ({ unfinished: () => losing }));
vi.stubGlobal("useRouter", () => ({ push }));
vi.stubGlobal("useI18n", () => ({ $localeRoute: (to: unknown) => to }));

const secret = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const signin = (next: string) => ({ name: "signin", query: { next } });
beforeEach(() => {
  vi.clearAllMocks();
  user.value = { username: "of the one before" };
  losing = [];
  signedInThere = false;
});

it("knows those on the list by their address, whatever page is asked for", async () => {
  const { known } = useAnotherBaraza();
  expect(await known("https://a.example/u/neema")).toBe(true);
  expect(await known("https://a.example:8443/u/neema")).toBe(false);
  expect(await known("https://b.example/")).toBe(false);
});

it("adds only the address, and asks for a sign-in that leads to the page", async () => {
  expect(await useAnotherBaraza().open("https://b.example/u/neema")).toBe("opened");
  expect(add.mock.calls).toEqual([["https://b.example"]]);
  expect(push.mock.calls).toEqual([[signin("/u/neema")]]);
});

it("goes straight on where somebody is still signed in", async () => {
  signedInThere = true;
  await useAnotherBaraza().open("https://b.example/u/neema");
  expect(push.mock.calls).toEqual([[signin("/u/neema")], ["/u/neema"]]);
});

it("opens an invitation for somebody with no account there", async () => {
  await useAnotherBaraza().open(`https://b.example/invite/${secret}`);
  expect(push).toHaveBeenLastCalledWith(`/invite/${secret}`);
});

it("changes nothing where it does not answer as a baraza", async () => {
  add.mockResolvedValueOnce({ message: "it answered, but not like a baraza" });
  expect(await useAnotherBaraza().open("https://b.example/")).toBe("noAnswer");
  expect(push).not.toHaveBeenCalled();
});

it("does not cut short a call or files on their way", async () => {
  losing = ["inCall"];
  expect(await useAnotherBaraza().open("https://b.example/")).toBe("busy");
  expect(add).not.toHaveBeenCalled();
});
