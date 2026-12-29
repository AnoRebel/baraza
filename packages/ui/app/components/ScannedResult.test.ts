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
for (const name of [
  "onBeforeUnmount",
  "ref",
  "shallowRef",
  "useId",
  "useTemplateRef",
  "watch",
] as const)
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
const other = {
  using: vi.fn(async () => used),
  known: vi.fn(async () => false),
  open: vi.fn(
    async (
      _url: string,
      _signal: AbortSignal,
      _anyway?: boolean,
    ): Promise<string | { leadsTo: string; unsure?: boolean }> => "opened",
  ),
};
let used = "";
let desktop = false;
vi.stubGlobal("useApi", () => ({ get }));
vi.stubGlobal("useRooms", () => ({ get: (id: string) => get(`/api/rooms/${id}`) }));
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useServerInfo", () => ({ info }));
vi.stubGlobal("useRouter", () => ({ push }));
// What a picture was last loaded from, which may be the baraza before.
vi.stubGlobal("useMediaBase", () => (desktop ? "https://before.example" : ""));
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
  used = "";
  info.value = { canonicalAddress: "chat.example.org", name: "Wajenzi wa Dar" };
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
  const unchecked =
    "We haven't checked whether it is a baraza. Open it only if you trust whoever gave you the code.";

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
      said: ["An invitation from mybaraza.org", unchecked],
      buttons: ["Open mybaraza.org"],
    });
    expect(asked).toEqual([]);
    expect(document.body.textContent).not.toContain(secret);
  });

  it("is a channel of a baraza this one does not know", async () => {
    answers[servers] = [{ domain: "elsewhere.example" }];
    expect(await scan(`${THERE}/rooms/${id}`)).toEqual({
      said: ["A channel on mybaraza.org", unchecked],
      buttons: ["Open mybaraza.org"],
    });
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
    expect(other.open).toHaveBeenCalledExactlyOnceWith(
      `${THERE}/invite/${secret}`,
      expect.any(AbortSignal),
      false,
    );
    expect(closed).toHaveBeenCalled();
  });

  it("says only what is known of one that is not on the list", async () => {
    expect(await scan(`${THERE}/rooms/${id}`)).toEqual({
      said: ["A channel on mybaraza.org", "If it is a baraza, it will be added to your list."],
      buttons: ["Add mybaraza.org"],
    });
  });

  it("offers to add one that does not say what it is, after every other choice", async () => {
    other.open.mockResolvedValueOnce("unsure");
    await scan(`${THERE}/invite/${secret}`);
    await press();
    expect(document.querySelector('[role="alert"]')!.textContent).toBe(
      "mybaraza.org did not say that it is a baraza. It may be a private one, or the address may be wrong. Add it only if you trust whoever gave you the address.",
    );
    const buttons = [...document.querySelectorAll("button")];
    expect(buttons.map((each) => each.textContent!.trim())).toEqual([
      "Add mybaraza.org",
      "Scan again",
      "Add it anyway",
    ]);
    expect(document.activeElement).not.toBe(buttons[2]);
    expect(other.open).toHaveBeenCalledTimes(1);

    buttons[2]!.click();
    await settled();
    expect(other.open).toHaveBeenLastCalledWith(
      `${THERE}/invite/${secret}`,
      expect.any(AbortSignal),
      true,
    );
    expect(closed).toHaveBeenCalled();
  });

  it("offers the one the address leads to, for the same page there", async () => {
    other.open.mockResolvedValueOnce({ leadsTo: "https://www.mybaraza.org" });
    await scan(`${THERE}/invite/${secret}`);
    await press();
    expect(document.querySelector('[role="alert"]')!.textContent).toBe(
      "mybaraza.org leads to www.mybaraza.org.",
    );
    const last = [...document.querySelectorAll("button")].at(-1)!;
    expect(last.textContent!.trim()).toBe("Add www.mybaraza.org");
    expect(document.activeElement).not.toBe(last);
    other.open.mockResolvedValueOnce("noAnswer");
    last.click();
    await settled();
    expect(other.open).toHaveBeenLastCalledWith(
      `https://www.mybaraza.org/invite/${secret}`,
      expect.any(AbortSignal),
      false,
    );
    expect(document.querySelector('[role="alert"]')!.textContent).toMatch(
      /^www\.mybaraza\.org did/,
    );
  });

  it("adds that one without asking again, where it does not say what it is either", async () => {
    other.open.mockResolvedValueOnce({ leadsTo: "https://www.mybaraza.org", unsure: true });
    await scan(`${THERE}/invite/${secret}`);
    await press();
    expect(document.querySelector('[role="alert"]')!.textContent).toMatch(
      /^mybaraza\.org leads to www\.mybaraza\.org\. www\.mybaraza\.org did not say that/,
    );
    const last = [...document.querySelectorAll("button")].at(-1)!;
    expect(last.textContent!.trim()).toBe("Add it anyway");
    last.click();
    await settled();
    expect(other.open).toHaveBeenLastCalledWith(
      `https://www.mybaraza.org/invite/${secret}`,
      expect.any(AbortSignal),
      true,
    );
  });

  it("does not offer that where nothing answered", async () => {
    other.open.mockResolvedValueOnce("noAnswer");
    await scan(THERE);
    await press();
    expect(document.body.textContent).not.toContain("Add it anyway");
  });

  it("stops waiting for an answer once the scanner is closed", async () => {
    other.open.mockReturnValueOnce(new Promise(() => {}));
    await scan(THERE);
    await press();
    const [, signal] = other.open.mock.calls[0]!;
    expect(signal.aborted).toBe(false);
    shown.close();
    expect(signal.aborted).toBe(true);
  });

  it("goes by the baraza in use now, and not by the one before", async () => {
    used = THERE;
    info.value = null;
    expect((await scan("https://before.example/u/neema")).buttons).toEqual(["Add before.example"]);
  });

  // The one in use says it is chat.example.org, and is reached somewhere else.
  describe("the address the one in use says it has", () => {
    beforeEach(() => void (used = "https://elsewhere.example"));

    it("is not where an invitation is taken on its word", async () => {
      expect((await scan(`${HERE}/invite/${secret}`)).buttons).toEqual(["Add chat.example.org"]);
      await press();
      expect(push).not.toHaveBeenCalled();
      expect(other.open.mock.calls[0]![0]).toBe(`${HERE}/invite/${secret}`);
    });

    it("comes after one on the list", async () => {
      other.known.mockResolvedValueOnce(true);
      expect((await scan(`${HERE}/u/neema`)).buttons).toEqual(["Open chat.example.org"]);
      expect(asked).toEqual([]);
      await press();
      expect(other.open).toHaveBeenCalled();
    });

    it("opens here otherwise, by a button that says where that is", async () => {
      expect(await scan(`${HERE}/u/neema`)).toEqual({
        said: ["neema", "@neema"],
        buttons: ["Open elsewhere.example"],
      });
      await press();
      expect(push).toHaveBeenCalledExactlyOnceWith("/u/neema");
    });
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

it.each([
  ["blank letters", "https://example.org/" + "\u3164".repeat(3) + "x", 3],
  ["blank dots", "https://example.org/\u2800x", 1],
  ["many empty lines", "https://example.org/" + "\n".repeat(400) + "x", 1],
  ["many spaces", "https://example.org/" + " ".repeat(400) + "x", 1],
])("shows where %s would put the rest out of sight", async (_, text, marks) => {
  expect((await scan(text)).text).toBe(`https://example.org/${"\uFFFD".repeat(marks)}x`);
});

it("keeps ordinary lines and spaces as they are", async () => {
  const text = "Table 4\n\n  Menu:  https://example.org/menu";
  expect((await scan(text)).text).toBe(text);
});

it("reads out what stands under the name, with the name", async () => {
  await scan(`${HERE}/u/neema`);
  const described = document.querySelector("h3")!.getAttribute("aria-describedby");
  expect(document.getElementById(described!)!.textContent).toBe("@neema");
});

it("keeps the button it showed when an answer comes late", async () => {
  vi.useFakeTimers();
  try {
    let answer = (_: unknown) => {};
    answers["/api/people/neema"] = new Promise((resolve) => (answer = resolve));
    shown = showComponent(ScannedResult, { found: readScanned(`${HERE}/u/neema`) });
    await vi.advanceTimersByTimeAsync(4000);
    const button = () => document.querySelector("button")!.textContent!.trim();
    expect(button()).toBe("Message neema");
    answer({ username: "neema", displayName: "Neema Mushi" });
    await vi.advanceTimersByTimeAsync(10);
    expect(button()).toBe("Message neema");
  } finally {
    vi.useRealTimers();
  }
});
