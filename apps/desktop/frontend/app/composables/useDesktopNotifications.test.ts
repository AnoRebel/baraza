// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import * as vue from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

/* Where a pressed notification leads, whenever it was pressed. */

const go = vi.hoisted(() => ({
  current: "https://a.example",
  pressed: () => {},
  opening: null as object | null,
}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On(_name: string, handler: typeof go.pressed) {
      go.pressed = handler;
      return () => {};
    },
  },
}));
vi.mock("#bindings/api", () => ({ Service: { CurrentServer: async () => go.current } }));
vi.mock("#bindings/notify", () => ({
  Service: {
    async Opening() {
      const target = go.opening;
      go.opening = null;
      return target;
    },
  },
}));

for (const name of ["onMounted", "onBeforeUnmount"] as const) {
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
  go.opening = target;
  go.pressed();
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

  it("opens where it was pressed before the page was there, and once", async () => {
    go.opening = message;
    opens();
    await flushPromises();
    opens();
    await flushPromises();
    expect(steps).toEqual(["go rooms-id r1 $m"]);
  });

  it("goes to its own baraza, where the session there still holds", async () => {
    opens();
    answer = { address: "me@b.example" };
    await press({ ...message, server: "https://b.example", who: "me@b.example" });
    expect(steps).toEqual(["use https://b.example", "go signin /rooms/r1 ", "go rooms-id r1 $m"]);
  });
});
