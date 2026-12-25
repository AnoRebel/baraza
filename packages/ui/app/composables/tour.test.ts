// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";

/*
 * Where "has this person seen it" is answered from.
 *
 * The record lives on the account, so an introduction given on the web client
 * is not given again on the desktop one. This browser keeps a copy that
 * answers immediately — a tour dismissed a moment ago should not reappear
 * while a request is in flight — and the account's copy wins once it arrives.
 */

const state = new Map<string, { value: unknown }>();
const requests: { method: string; path: string; body?: unknown }[] = [];

let storedOnServer: unknown = {};
let serverReachable = true;

vi.stubGlobal("useState", (key: string, init: () => unknown) => {
  if (!state.has(key)) state.set(key, { value: init() });
  return state.get(key)!;
});
vi.stubGlobal("computed", (fn: () => unknown) => ({
  get value() {
    return fn();
  },
}));
let person = "person-1";
vi.stubGlobal("useAuth", () => ({ user: { value: { id: person } } }));
vi.stubGlobal("useI18n", () => ({ $ts: (key: string) => key }));
vi.stubGlobal("useApi", () => ({
  async get(path: string) {
    requests.push({ method: "GET", path });
    if (!serverReachable) throw new Error("offline");
    return storedOnServer;
  },
  async put(path: string, body: unknown) {
    requests.push({ method: "PUT", path, body });
    if (!serverReachable) throw new Error("offline");
    storedOnServer = body;
    return body;
  },
}));

/*
 * The library that draws an introduction, standing in for the parts used here:
 * it starts at a step, moves on, and is dismissed or taken down.
 */
let drawn: FakeDriver[] = [];
interface Config {
  steps: { element: string }[];
  onHighlightStarted: () => void;
  onDestroyStarted: () => void;
}
class FakeDriver {
  at: number | undefined;
  up = false;
  constructor(public config: Config) {}
  drive(at: number) {
    drawn.push(this);
    this.up = true;
    this.moveTo(at);
  }
  moveTo(at: number) {
    this.at = at;
    this.config.onHighlightStarted();
  }
  getActiveIndex = () => this.at;
  getActiveElement = () => document.querySelector(this.config.steps[this.at!]!.element);
  dismiss = () => this.config.onDestroyStarted();
  destroy = () => (this.up = false);
}
vi.mock("driver.js", () => ({ driver: (config: Config) => new FakeDriver(config) }));
vi.mock("driver.js/dist/driver.css", () => ({}));
vi.mock("#layers/ui/app/assets/css/tour.css", () => ({}));

const { useTour } = await import("./useTour");

describe("remembering which introductions were given", () => {
  beforeEach(() => {
    state.clear();
    requests.length = 0;
    storedOnServer = {};
    serverReachable = true;
    localStorage.clear();
  });

  it("does not offer a tour the account says was seen", async () => {
    // Given on another client, and never in this browser.
    storedOnServer = { seen: ["chat"], reached: {} };

    expect(await useTour().offered("chat")).toBe(false);
  });

  it("offers one the account has no record of", async () => {
    expect(await useTour().offered("chat")).toBe(true);
  });

  /*
   * The whole point of moving this off the browser. Before, a fresh browser
   * meant a fresh record, so the same person met the same introduction on
   * every device they signed in from.
   */
  it("asks the account rather than only this browser", async () => {
    storedOnServer = { seen: ["chat"], reached: {} };

    await useTour().offered("chat");

    expect(requests.some((r) => r.path.includes("/preferences/tours"))).toBe(true);
  });

  /* Signing out does not open the page afresh, so the next person is here on it. */
  it("asks again for somebody else on the same page", async () => {
    storedOnServer = { seen: ["chat"], reached: {} };
    expect(await useTour().offered("chat")).toBe(false);

    person = "person-2";
    try {
      storedOnServer = {};
      expect(await useTour().offered("chat")).toBe(true);
    } finally {
      person = "person-1";
    }
  });

  /* Once, not per screen that might give one. */
  it("asks only once", async () => {
    const tour = useTour();
    await tour.offered("chat");
    await tour.offered("chat");

    expect(requests.filter((r) => r.method === "GET")).toHaveLength(1);
  });

  /*
   * A server that cannot be reached leaves this working as it did before any
   * of this existed: the browser's own copy answers.
   */
  it("falls back to this browser when the account cannot be reached", async () => {
    serverReachable = false;
    localStorage.setItem("baraza.tours.person-1", JSON.stringify({ seen: ["chat"], reached: {} }));

    expect(await useTour().offered("chat")).toBe(false);
  });

  it("sends a forgotten tour to the account", async () => {
    storedOnServer = { seen: ["chat"], reached: { chat: 2 } };
    const tour = useTour();
    await tour.offered("chat");

    tour.forget("chat");
    await Promise.resolve();

    const written = requests.find((r) => r.method === "PUT");
    expect(written, "asking to see a tour again reached only this device").toBeDefined();
    expect((written?.body as { seen: string[] }).seen).not.toContain("chat");
  });

  /* And it is offered again afterwards, which is what forgetting is for. */
  it("offers a forgotten tour again", async () => {
    storedOnServer = { seen: ["chat"], reached: {} };
    const tour = useTour();
    expect(await tour.offered("chat")).toBe(false);

    tour.forget("chat");

    expect(await tour.offered("chat")).toBe(true);
  });
});

describe("giving an introduction", () => {
  const steps = ["one", "two", "three"].map((name) => ({ element: `#${name}` }));
  const always = () => true;

  /** A control on the page, on the screen unless told otherwise. */
  function control(id: string, left = 100) {
    const element = document.createElement("button");
    element.id = id;
    element.getBoundingClientRect = () => new DOMRect(left, 100, 40, 20);
    document.body.append(element);
    return element;
  }

  const settled = () => new Promise((done) => setTimeout(done));

  beforeEach(() => {
    state.clear();
    requests.length = 0;
    storedOnServer = { seen: ["chat"], reached: {} };
    serverReachable = true;
    localStorage.clear();
    document.body.innerHTML = "";
    drawn = [];
  });

  it("passes over a step whose target is missing or off the screen", async () => {
    control("one", -240);
    control("three");
    await useTour().give("files", steps, always);

    expect(drawn[0]!.config.steps.map((step) => step.element)).toEqual(["#three"]);
  });

  it("is not given, nor recorded as seen, with nothing to point at", async () => {
    const tour = useTour();
    await tour.give("files", steps, always);

    expect(drawn).toHaveLength(0);
    expect(await tour.offered("files")).toBe(true);
  });

  it("resumes at the step it was left at, counting those passed over", async () => {
    storedOnServer = { seen: ["chat"], reached: { files: 2 } };
    control("two");
    control("three");
    const tour = useTour();
    await tour.offered("files");
    await tour.give("files", steps, always);

    expect(drawn[0]!.at).toBe(1);
  });

  it("puts how far somebody read on the account, so any device resumes there", async () => {
    steps.forEach(({ element }) => control(element.slice(1)));
    await useTour().give("files", steps, always);
    drawn[0]!.moveTo(1);
    await settled();

    expect(storedOnServer).toEqual({ seen: ["chat"], reached: { files: 1 } });
  });

  it("is recorded as seen when dismissed, beside what was already seen", async () => {
    control("one");
    const tour = useTour();
    await tour.offered("files");
    await tour.give("files", steps, always);
    drawn[0]!.dismiss();
    await settled();

    expect((storedOnServer as { seen: string[] }).seen).toEqual(["chat", "files"]);
    expect(drawn[0]!.up).toBe(false);
  });

  it("is not given when another device finished it since this one asked", async () => {
    control("one");
    const tour = useTour();
    expect(await tour.offered("files")).toBe(true);
    storedOnServer = { seen: ["chat", "files"], reached: {} };
    await tour.give("files", steps, always);

    expect(drawn).toHaveLength(0);
  });

  it("is not given when something came up while it loaded", async () => {
    control("one");
    await useTour().give("files", steps, () => false);

    expect(drawn).toHaveLength(0);
  });

  it("is not given over one already on the screen", async () => {
    control("one");
    const tour = useTour();
    await Promise.all([tour.give("files", steps, always), tour.give("files", steps, always)]);

    expect(drawn).toHaveLength(1);
  });

  it("gives the keyboard back to where it was", async () => {
    control("one");
    const before = control("before");
    before.focus();
    await useTour().give("files", steps, always);
    control("popover").focus();
    drawn[0]!.dismiss();

    expect(document.activeElement).toBe(before);
  });

  it("gets out of the way when somebody uses what it points at, and goes on from there", async () => {
    steps.forEach(({ element }) => control(element.slice(1)));
    const tour = useTour();
    await tour.offered("files");
    await tour.give("files", steps, always);
    document.querySelector<HTMLElement>("#one")!.click();

    expect(drawn[0]!.up).toBe(false);
    expect(await tour.offered("files")).toBe(true);
    await tour.give("files", steps, always);
    expect(drawn[1]!.at).toBe(1);
  });

  it("is seen once somebody uses the last thing it points at", async () => {
    control("three");
    const tour = useTour();
    await tour.give("files", steps, always);
    document.querySelector<HTMLElement>("#three")!.click();

    expect(await tour.offered("files")).toBe(false);
  });
});
