// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import * as names from "../lib/names";
import { readScanned } from "../lib/scanned";
import { compileComponent, settled, showComponent } from "../lib/testing/compile";

/* What is said of a code, where its one button leads, and who is asked before it is pressed. */

const translate = (key: string, values: Record<string, string> = {}) =>
  String(
    key
      .split(".")
      .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en) ??
      key,
  ).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!);
for (const name of ["computed", "ref", "useTemplateRef", "watch"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $ts: translate }));

const user = vue.ref<{ username: string } | null>(null);
const info = vue.ref<{ canonicalAddress: string; name: string } | null>({
  canonicalAddress: "chat.example.org",
  name: "Wajenzi wa Dar",
});
let answers: Record<string, unknown> = {};
const asked: string[] = [];
const get = async (path: string) => {
  asked.push(path);
  if (!(path in answers)) throw new Error("not found");
  return answers[path];
};
const push = vi.fn(async () => {});
const other = { known: vi.fn(async () => false), open: vi.fn(async () => "opened") };
let desktop = false;
vi.stubGlobal("useApi", () => ({ get }));
vi.stubGlobal("useRooms", () => ({ get: (id: string) => get(`/api/rooms/${id}`) }));
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useServerInfo", () => ({ info }));
vi.stubGlobal("useRouter", () => ({ push }));
vi.stubGlobal("useMediaBase", () => "");
vi.stubGlobal("useOtherBaraza", () => (desktop ? other : null));

const Button = vue.defineComponent(
  (_, { slots }) =>
    () =>
      vue.h("button", slots.default?.()),
);
const Textarea = vue.defineComponent({
  props: ["modelValue", "label"],
  setup: (props) => () => vue.h("textarea", { value: props.modelValue }),
});
const ScannedResult = compileComponent(join(import.meta.dirname, "ScannedResult.vue"), {
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/spinner": { Spinner: vue.defineComponent(() => () => null) },
  "#layers/ui/app/components/ui/textarea": { Textarea },
  "#layers/ui/app/lib/names": names,
});

const secret = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const id = "0199f6f2-3c1e-7d5a-9a43-0d6d7b0f2c11";
const HERE = "https://chat.example.org";
const THERE = "https://mybaraza.org";
const servers = "/api/federation/servers";

let shown: ReturnType<typeof showComponent>;
const closed = vi.fn();
async function scan(text: string) {
  shown = showComponent(ScannedResult, { found: readScanned(text), onClose: closed });
  await settled();
  const said = [...document.querySelectorAll("h3, p")].map((each) => each.textContent!.trim());
  const buttons = [...document.querySelectorAll("button, a")].map((e) => e.textContent!.trim());
  // Beside the way back.
  expect(buttons.pop()).toBe("Scan again");
  expect(push).not.toHaveBeenCalled();
  expect(other.open).not.toHaveBeenCalled();
  expect(asked.join()).not.toContain(secret);
  return { said, buttons, text: document.querySelector("textarea")?.value };
}
async function press() {
  document.querySelector<HTMLElement>("button")!.click();
  await settled();
}

beforeEach(() => {
  user.value = { username: "Amina" };
  answers = {};
  asked.length = 0;
  desktop = false;
  vi.clearAllMocks();
});
afterEach(() => {
  shown.close();
  document.body.innerHTML = "";
});

describe("something on this baraza", () => {
  it("is a person by their name, who is not messaged from here", async () => {
    answers["/api/people/neema"] = { username: "neema", displayName: "Neema Mushi" };
    expect(await scan(`${HERE}/u/neema`)).toEqual({
      said: ["Neema Mushi", "@neema"],
      buttons: ["Message Neema Mushi"],
    });
    await press();
    expect(push).toHaveBeenCalledExactlyOnceWith("/u/neema");
    expect(closed).toHaveBeenCalled();
  });

  it("is somebody by their username where nobody answers, and yourself by neither", async () => {
    expect((await scan(`${HERE}/u/neema`)).buttons).toEqual(["Message neema"]);
    shown.close();
    document.body.innerHTML = "";
    expect(await scan(`${HERE}/u/amina`)).toEqual({
      said: ["This is your own code."],
      buttons: [],
    });
  });

  it.each([
    [false, "Join Wajenzi"],
    [true, "Open Wajenzi"],
  ])("is a channel, with somebody in it %s", async (member, button) => {
    answers[`/api/rooms/${id}`] = { name: "Wajenzi", member, visibility: "public" };
    expect(await scan(`${HERE}/rooms/${id}`)).toEqual({
      said: ["Wajenzi", "Public channel"],
      buttons: [button],
    });
    await press();
    expect(push).toHaveBeenCalledExactlyOnceWith(`/rooms/${id}`);
  });

  it("is a channel that cannot be named, whose page says why", async () => {
    expect(await scan(`${HERE}/rooms/${id}`)).toEqual({
      said: ["A channel on this baraza"],
      buttons: ["Open the channel"],
    });
  });

  it("is an invitation, and nobody is asked about it", async () => {
    expect(await scan(`${HERE}/invite/${secret}`)).toEqual({
      said: ["You have been invited to Wajenzi wa Dar"],
      buttons: ["Open the invitation"],
    });
    expect(asked).toEqual([]);
    await press();
    expect(push).toHaveBeenCalledExactlyOnceWith(`/invite/${secret}`);
  });

  it("is a page of this one by the address in the browser too", async () => {
    info.value = { ...info.value!, canonicalAddress: "" };
    try {
      expect((await scan(`${window.location.origin}/u/neema`)).buttons).toEqual(["Message neema"]);
    } finally {
      info.value = { ...info.value!, canonicalAddress: "chat.example.org" };
    }
  });
});

describe("something on another baraza, on the web", () => {
  const link = () => document.querySelector("a")!;

  it("is a person who cannot be messaged from here", async () => {
    expect(await scan(`${THERE}/u/neema`)).toEqual({
      said: [
        "neema is on mybaraza.org",
        "To message them, you need an account there, or a channel you are both in.",
      ],
      buttons: ["Open mybaraza.org"],
    });
    expect(asked).toEqual([]);
    expect(link().href).toBe(`${THERE}/u/neema`);
    expect(link().target).toBe("_blank");
    expect(link().rel).toBe("noopener noreferrer");
  });

  it("is an invitation, named by where it leads and shown without its secret", async () => {
    expect(await scan(`${THERE}/invite/${secret}`)).toEqual({
      said: [
        "You have been invited to mybaraza.org",
        "That is another baraza, not the one you are using.",
      ],
      buttons: ["Open mybaraza.org"],
    });
    expect(asked).toEqual([]);
    expect(document.body.textContent).not.toContain(secret);
  });

  it("is a channel of a baraza this one does not know", async () => {
    answers[servers] = [{ domain: "elsewhere.example" }];
    const { buttons } = await scan(`${THERE}/rooms/${id}`);
    expect(buttons).toEqual(["Open mybaraza.org"]);
    expect(asked).toEqual([servers]);
  });

  it("is a channel of a connected baraza, which can be joined from here", async () => {
    answers[servers] = [{ domain: "mybaraza.org" }];
    expect((await scan(`${THERE}/rooms/${id}`)).buttons).toEqual([
      "See the channels of mybaraza.org",
    ]);
    await press();
    expect(push).toHaveBeenCalledExactlyOnceWith("/servers/mybaraza.org");
  });

  it("is a channel of a connected baraza that somebody here is in", async () => {
    answers[servers] = [{ domain: "mybaraza.org" }];
    answers[`/api/rooms/${id}`] = { name: "Wajenzi", member: false, visibility: "public" };
    expect(await scan(`${THERE}/rooms/${id}`)).toEqual({
      said: ["Wajenzi", "A channel on mybaraza.org"],
      buttons: ["Join Wajenzi"],
    });
  });

  it("is only an address where nobody can say it is a baraza", async () => {
    answers[servers] = [];
    expect(await scan(THERE)).toEqual({
      said: [
        "This is a web address",
        "We can't tell whether it is a baraza, so it is not opened from here.",
      ],
      buttons: [],
      text: `${THERE}/`,
    });
  });
});

describe("something on another baraza, on the desktop", () => {
  beforeEach(() => void (desktop = true));

  it("offers to add it, and goes only when that is pressed", async () => {
    expect((await scan(`${THERE}/invite/${secret}`)).buttons).toEqual(["Add mybaraza.org"]);
    await press();
    expect(other.open).toHaveBeenCalledExactlyOnceWith(`${THERE}/invite/${secret}`);
    expect(closed).toHaveBeenCalled();
  });

  it("speaks of no other baraza where none is in use yet", async () => {
    const before = info.value;
    info.value = null;
    user.value = null;
    try {
      expect(await scan(`${THERE}/rooms/${id}`)).toEqual({
        said: ["A channel on mybaraza.org"],
        buttons: ["Add mybaraza.org"],
      });
    } finally {
      info.value = before;
    }
  });

  it("offers to open one that is on the list", async () => {
    other.known.mockResolvedValueOnce(true);
    expect((await scan(`${THERE}/u/neema`)).buttons).toEqual(["Open mybaraza.org"]);
  });

  it("says that something did not answer as a baraza, and stays", async () => {
    other.open.mockResolvedValueOnce("noAnswer");
    await scan(THERE);
    await press();
    expect(document.querySelector("[role=alert]")!.textContent).toBe(
      "mybaraza.org did not answer as a baraza. Check the address and your connection.",
    );
    expect(closed).not.toHaveBeenCalled();
  });
});

it("shows anything else as it is written, with what would disguise it made plain", async () => {
  expect(await scan("https://example.org/\u202Egro.azarab")).toEqual({
    said: ["This isn't a Baraza code"],
    buttons: [],
    text: "https://example.org/\uFFFDgro.azarab",
  });
  expect(document.querySelector("a")).toBeNull();
  expect(asked).toEqual([]);
});
