// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import * as vue from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

/* Where a pressed notification leads, whenever it was pressed. */

const go = vi.hoisted(() => ({
  current: "https://a.example",
  pressed: () => {},
  opening: null as object | null,
  // What the other baraza says, asked from here.
  there: { removed: false, answers: true, who: "" },
  answered: null as Promise<void> | null,
  asked: [] as string[],
}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On(_name: string, handler: typeof go.pressed) {
      go.pressed = handler;
      return () => {};
    },
  },
}));
vi.mock("#bindings/api", () => ({
  Service: {
    CurrentServer: async () => go.current,
    SessionHere: async () => ({ held: Boolean(go.there.who), who: go.there.who }),
    async WhoIsAt(server: string) {
      go.asked.push(server);
      await go.answered;
      return go.there;
    },
  },
}));
vi.mock("#bindings/notify", () => ({
  Service: {
    async Opening() {
      const target = go.opening;
      go.opening = null;
      return target;
    },
  },
}));

for (const name of ["ref", "onMounted", "onBeforeUnmount"] as const) {
  vi.stubGlobal(name, vue[name]);
}

const steps: string[] = [];
const user = vue.ref<{ address: string } | null>(null);
vi.stubGlobal("useAuth", () => ({
  user,
  async refresh() {
    user.value = go.there.who ? { address: go.there.who } : null;
  },
}));
vi.stubGlobal("useServers", () => ({
  async use(url: string) {
    go.current = url;
    steps.push(`use ${url}`);
  },
}));
const joining = vue.ref(false);
const page = vue.ref({ fullPath: "" });
const calls = vue.ref<Record<string, object>>({});
vi.stubGlobal("useCall", () => ({
  calls,
  joining,
  waitingIn: vue.ref(null),
  async leaveAll() {
    calls.value = {};
    steps.push(`leave the call on ${go.current}`);
    await new Promise((resolve) => setTimeout(resolve));
  },
}));
interface Place {
  name: string;
  params?: { id: string };
  query?: { at?: string; next?: string };
}
vi.stubGlobal("useI18n", () => ({ $localeRoute: (place: Place) => place }));
vi.stubGlobal("useRouter", () => ({
  currentRoute: page,
  resolve: (place: Place) => ({ fullPath: `/rooms/${place.params?.id}` }),
  async push(place: Place) {
    steps.push(
      `go ${place.name} ${place.params?.id ?? place.query?.next ?? ""} ${place.query?.at ?? ""}`,
    );
  },
}));

const { useNotificationOpens } = await import("./useDesktopNotifications");

function opens() {
  let given!: ReturnType<typeof useNotificationOpens>;
  mount(vue.defineComponent({ setup: () => ((given = useNotificationOpens()), () => null) }));
  return given;
}
async function press(target: object) {
  go.opening = target;
  go.pressed();
  await flushPromises();
}

const message = { server: "https://a.example", room: "r1", message: "$m", who: "me@a.example" };

const there = { ...message, server: "https://b.example", who: "me@b.example" };

beforeEach(() => {
  steps.length = 0;
  go.current = "https://a.example";
  user.value = { address: "me@a.example" };
  go.there = { removed: false, answers: true, who: "me@b.example" };
  go.answered = null;
  page.value = { fullPath: "/rooms/r0" };
  go.asked = [];
  calls.value = {};
  document.body.innerHTML = "";
});

describe("a pressed notification", () => {
  it("opens the conversation at the message", async () => {
    opens();
    await press(message);
    expect(steps).toEqual(["go rooms-id r1 $m"]);
  });

  it("opens where it was pressed before the page was there, and once", async () => {
    go.opening = message;
    opens();
    await flushPromises();
    opens();
    await flushPromises();
    expect(steps).toEqual(["go rooms-id r1 $m"]);
  });

  it("goes to its own baraza, where the session there still holds", async () => {
    const { question } = opens();
    await press(there);
    expect(question.value).toBeNull();
    expect(steps).toEqual(["use https://b.example", "go signin /rooms/r1 ", "go rooms-id r1 $m"]);
  });
});

describe("a notification from another baraza", () => {
  it.each([
    ["its person is no longer signed in there", { who: "" }, "signedOut"],
    ["somebody else is", { who: "other@b.example" }, "signedOut"],
    ["it does not answer", { answers: false }, "unreachable"],
    ["it was removed", { removed: true, answers: false }, "unknown"],
  ])("changes nothing here where %s, but says so", async (_, says, why) => {
    const { question } = opens();
    Object.assign(go.there, says);
    await press(there);
    expect(question.value).toMatchObject({ why, losing: [] });
    expect(go.asked).toEqual(["https://b.example"]);
    expect([steps, go.current, user.value]).toEqual([
      [],
      "https://a.example",
      { address: "me@a.example" },
    ]);
  });

  it("asks before ending a call or leaving files behind", async () => {
    const { question, answer } = opens();
    calls.value = { r9: {} };
    document.body.innerHTML = "<div data-uploads></div><div data-transfer-under-way></div>";
    await press(there);
    expect(question.value).toMatchObject({ losing: ["inCall", "filesNotSent", "fileOnItsWay"] });
    expect(question.value!.why).toBeUndefined();
    expect(steps).toEqual([]);

    await answer();
    // While its own baraza can still be told.
    expect(steps).toEqual([
      "leave the call on https://a.example",
      "use https://b.example",
      "go signin /rooms/r1 ",
      "go rooms-id r1 $m",
    ]);
  });

  it("stops at signing in there, once that is chosen", async () => {
    const { answer } = opens();
    go.there.who = "";
    await press(there);
    await answer();
    expect(steps).toEqual(["use https://b.example", "go signin /rooms/r1 "]);
  });

  it("asks it again when told to, and offers the list where it is not on it", async () => {
    const { question, answer } = opens();
    go.there.answers = false;
    await press(there);
    go.there.removed = true;
    await answer();
    expect([go.asked.length, question.value!.why, steps.length]).toEqual([2, "unknown", 0]);
    await answer();
    expect(steps).toEqual(["go servers  "]);
  });

  it("goes there from the list too where it would cost something", async () => {
    const { question, answer } = opens();
    calls.value = { r9: {} };
    go.there.removed = true;
    await press(there);
    expect(question.value).toMatchObject({ why: "unknown", losing: ["inCall"] });
    await answer();
    expect(steps).toEqual(["leave the call on https://a.example", "go servers  "]);
  });

  it("takes whoever is signed in there where it names nobody", async () => {
    const { question } = opens();
    await press({ ...there, who: undefined });
    expect([question.value, steps.at(-1)]).toEqual([null, "go rooms-id r1 $m"]);
    steps.length = 0;
    go.current = "https://a.example";
    go.there.who = "";
    await press({ ...there, who: undefined });
    expect([question.value?.why, steps]).toEqual(["signedOut", []]);
  });

  it("says that it is being asked, once that takes a while", async () => {
    vi.useFakeTimers();
    const { asking } = opens();
    let reply!: () => void;
    go.answered = new Promise((resolve) => (reply = resolve));
    go.opening = there;
    go.pressed();
    await vi.advanceTimersByTimeAsync(300);
    expect(asking.value).toBe(false);
    await vi.advanceTimersByTimeAsync(300);
    expect(asking.value).toBe(true);
    reply();
    await vi.advanceTimersByTimeAsync(0);
    expect([asking.value, steps.at(-1)]).toEqual([false, "go rooms-id r1 $m"]);
    vi.useRealTimers();
  });

  it("does not say so once another was pressed instead", async () => {
    vi.useFakeTimers();
    const { asking } = opens();
    go.answered = new Promise(() => {});
    go.opening = there;
    go.pressed();
    await vi.advanceTimersByTimeAsync(300);
    go.opening = message;
    go.pressed();
    await vi.advanceTimersByTimeAsync(600);
    expect([asking.value, steps]).toEqual([false, ["go rooms-id r1 $m"]]);
    vi.useRealTimers();
  });

  it("leaves somebody alone who has gone on to something else meanwhile", async () => {
    vi.useFakeTimers();
    const { question, asking } = opens();
    let reply!: () => void;
    go.answered = new Promise((resolve) => (reply = resolve));
    go.opening = there;
    go.pressed();
    await vi.advanceTimersByTimeAsync(600);
    page.value = { fullPath: "/rooms/r5" };
    reply();
    await vi.advanceTimersByTimeAsync(0);
    expect([question.value, asking.value, steps]).toEqual([null, false, []]);
    vi.useRealTimers();
  });

  it("stops going there when another is pressed on the way", async () => {
    const { answer } = opens();
    calls.value = { r9: {} };
    await press(there);
    const going = answer();
    await press(message);
    await going;
    await flushPromises();
    expect(go.current).toBe("https://a.example");
    expect(steps.at(-1)).toBe("go rooms-id r1 $m");
    expect(steps.filter((step) => step.startsWith("use"))).toEqual([]);
  });

  it("gives way to a later press", async () => {
    const { question } = opens();
    go.there.answers = false;
    go.opening = there;
    go.pressed();
    await press(message);
    expect([question.value, steps]).toEqual([null, ["go rooms-id r1 $m"]]);
  });
});
