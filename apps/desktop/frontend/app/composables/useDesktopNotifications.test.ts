// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import * as vue from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

/*
 * Where a pressed notification leads, and what becomes of a reply it says was
 * not sent.
 */

const go = vi.hoisted(() => ({
  current: "https://a.example",
  press: (_event: { data: unknown }) => {},
}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On(_name: string, handler: typeof go.press) {
      go.press = handler;
      return () => {};
    },
  },
}));
vi.mock("#bindings/api", () => ({ Service: { CurrentServer: async () => go.current } }));
vi.mock("#bindings/notify", () => ({ Service: {} }));

for (const name of ["watch", "onMounted", "onBeforeUnmount"] as const) {
  vi.stubGlobal(name, vue[name]);
}

const steps: string[] = [];
const user = vue.ref<{ address: string } | null>(null);
// Who the other baraza says is signed in, once asked.
let answer: { address: string } | null = null;
vi.stubGlobal("useAuth", () => ({
  user,
  async refresh() {
    user.value = answer;
  },
}));
vi.stubGlobal("useServers", () => ({
  async use(url: string) {
    go.current = url;
    steps.push(`use ${url}`);
  },
}));
vi.stubGlobal("useDrafts", () => ({
  add: (key: string, text: string) => steps.push(`add ${key}: ${text}`),
}));
interface Place {
  name: string;
  params?: { id: string };
  query?: { at?: string; next?: string };
}
vi.stubGlobal("useI18n", () => ({ $localeRoute: (place: Place) => place }));
vi.stubGlobal("useRouter", () => ({
  resolve: (place: Place) => ({ fullPath: `/rooms/${place.params?.id}` }),
  async push(place: Place) {
    steps.push(
      `go ${place.name} ${place.params?.id ?? place.query?.next} ${place.query?.at ?? ""}`,
    );
  },
}));

const { useNotificationOpens } = await import("./useDesktopNotifications");

function opens() {
  mount(vue.defineComponent({ setup: () => (useNotificationOpens(), () => null) }));
}
async function press(target: object) {
  go.press({ data: [target] });
  await flushPromises();
}

const message = { server: "https://a.example", room: "r1", message: "$m", who: "me@a.example" };

beforeEach(() => {
  steps.length = 0;
  go.current = "https://a.example";
  user.value = { address: "me@a.example" };
  answer = null;
});

describe("a pressed notification", () => {
  it("opens the conversation at the message", async () => {
    opens();
    await press(message);
    expect(steps).toEqual(["go rooms-id r1 $m"]);
  });

  it("puts an unsent reply in the message box first", async () => {
    opens();
    await press({ ...message, text: "on my way" });
    await press({ ...message, thread: "$root", text: "yes" });
    expect(steps).toEqual([
      "add r1: on my way",
      "go rooms-id r1 $m",
      "add r1/thread/$root: yes",
      "go rooms-id r1 $m",
    ]);
  });

  it("goes to its own baraza, where the session there still holds", async () => {
    opens();
    answer = { address: "me@b.example" };
    await press({ ...message, server: "https://b.example", who: "me@b.example", text: "yes" });
    expect(steps).toEqual([
      "use https://b.example",
      "go signin /rooms/r1 ",
      "add r1: yes",
      "go rooms-id r1 $m",
    ]);
  });

  it("keeps the words for whoever wrote them, until they sign in", async () => {
    opens();
    await press({ ...message, server: "https://b.example", who: "me@b.example", text: "yes" });
    expect(steps).toEqual(["use https://b.example", "go signin /rooms/r1 "]);

    user.value = { address: "other@b.example" };
    await flushPromises();
    expect(steps).toHaveLength(2);

    user.value = { address: "me@b.example" };
    await flushPromises();
    expect(steps[2]).toBe("add r1: yes");

    // Once only.
    user.value = null;
    await flushPromises();
    user.value = { address: "me@b.example" };
    await flushPromises();
    expect(steps).toHaveLength(3);
  });
});
