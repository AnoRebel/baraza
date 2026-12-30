// @vitest-environment jsdom
import { resolve } from "node:path";

import * as vue from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";

/* A page of another baraza, reached from a code somebody scanned. */

const go = vi.hoisted(() => ({
  servers: [] as string[],
  current: "",
  answers: async (): Promise<{ baraza: boolean; leadsTo?: string }> => ({ baraza: true }),
  steps: [] as string[],
  here: { held: false, who: "" },
}));
vi.mock("#bindings/api", () => ({
  Service: {
    Servers: async () => [...go.servers],
    CurrentServer: async () => go.current,
    async Reachable(url: string) {
      go.steps.push(`ask ${url}`);
      return go.answers();
    },
    async UseServer(url: string) {
      go.steps.push(`use ${url}`);
      if (!go.servers.includes(url)) go.servers.push(url);
      go.current = url;
    },
    SessionHere: async () => go.here,
  },
}));
vi.mock("#bindings/notify", () => ({ Service: {} }));
vi.mock("@wailsio/runtime", () => ({ Events: {} }));

for (const name of ["ref", "computed", "onMounted", "onBeforeUnmount"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useState", (_name: string, initial: () => unknown) => vue.ref(initial()));
vi.stubGlobal("useServerInfo", () => ({ askAgain: async () => {} }));

const user = vue.ref<{ id?: string; address: string } | null>(null);
/** Who is signed in at the other one, where it can be asked. */
let there: { address: string } | "out of reach" | null = null;
vi.stubGlobal("useAuth", () => ({
  leave: () => (user.value = null),
  user,
  // As the real one does when it is out of reach: whoever was here last, unless
  // that is known to be somebody else.
  async refresh(address?: string) {
    if (there !== "out of reach") user.value = there;
    else if (address && user.value?.address !== address) user.value = null;
  },
}));
const calls = vue.ref<Record<string, object>>({});
vi.stubGlobal("useCall", () => ({ calls, joining: vue.ref(false), waitingIn: vue.ref(null) }));
interface Place {
  name: string;
  query: { next: string };
}
vi.stubGlobal("useRouter", () => ({
  async push(to: string | Place) {
    go.steps.push(typeof to === "string" ? `go ${to}` : `go ${to.name} ${to.query.next}`);
  },
}));
vi.stubGlobal("useI18n", () => ({
  $localeRoute: (to: unknown) => to,
  $t: (key: string) => key,
  $ts: (key: string) => key,
}));

const { useServers } = await import("./useServers");
vi.stubGlobal("useServers", useServers);
const { useUnfinished } = await import("./useDesktopNotifications");
vi.stubGlobal("useUnfinished", useUnfinished);
const { useAnotherBaraza } = await import("./useAnotherBaraza");

const secret = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const waiting = () => new AbortController().signal;
const open = (url: string, signal = waiting()) => useAnotherBaraza().open(url, signal);

beforeEach(() => {
  go.servers = ["https://a.example"];
  go.current = "https://a.example";
  go.answers = async () => ({ baraza: true });
  go.steps = [];
  go.here = { held: false, who: "" };
  user.value = { address: "before@a.example" };
  there = null;
  calls.value = {};
  document.body.innerHTML = "";
});

it("adds only the address, and asks for a sign-in that leads to the page", async () => {
  expect(await open("https://b.example/u/neema")).toBe("opened");
  expect(go.steps).toEqual([
    "ask https://b.example",
    "use https://b.example",
    "go signin /u/neema",
  ]);
});

it("goes straight on where somebody is still signed in", async () => {
  there = { address: "neema@b.example" };
  await open("https://b.example/u/neema");
  expect(go.steps.slice(-2)).toEqual(["go signin /u/neema", "go /u/neema"]);
});

it("opens an invitation for somebody with no account there", async () => {
  await open(`https://b.example/invite/${secret}`);
  expect(go.steps.at(-1)).toBe(`go /invite/${secret}`);
});

it("does not go on as whoever was at the one before, where it cannot be asked", async () => {
  there = "out of reach";
  await open("https://b.example/u/neema");
  expect(user.value).toBeNull();
  expect(go.steps.at(-1)).toBe("go signin /u/neema");
});

it("changes nothing where nothing answers", async () => {
  go.answers = async () => {
    throw new Error("nothing answered at https://b.example");
  };
  expect(await open("https://b.example/")).toBe("noAnswer");
  expect(go.steps).toEqual(["ask https://b.example"]);
  expect(go.current).toBe("https://a.example");
});

describe("one that answers, but does not say that it is a baraza", () => {
  beforeEach(() => void (go.answers = async () => ({ baraza: false })));

  it("is not added, until somebody asks for that", async () => {
    const page = `https://b.example/invite/${secret}`;
    expect(await open(page)).toBe("unsure");
    expect(go.steps).toEqual(["ask https://b.example"]);
    expect(go.servers).toEqual(["https://a.example"]);

    go.steps = [];
    expect(await useAnotherBaraza().open(page, waiting(), true)).toBe("opened");
    expect(go.steps).toEqual([
      "use https://b.example",
      `go signin /invite/${secret}`,
      `go /invite/${secret}`,
    ]);
  });

  it("is not added then either during a call, or once the scanner is closed", async () => {
    const closed = AbortSignal.abort();
    expect(await useAnotherBaraza().open("https://b.example/", closed, true)).toBe("stopped");
    calls.value = { r1: {} };
    expect(await useAnotherBaraza().open("https://b.example/", waiting(), true)).toBe("busy");
    expect(go.steps).toEqual([]);
  });
});

it("adds nothing where the address leads to another, and says which", async () => {
  go.answers = async () => ({ baraza: true, leadsTo: "https://www.b.example" });
  expect(await open("https://b.example/u/neema")).toEqual({
    leadsTo: "https://www.b.example",
    unsure: false,
  });
  expect(go.steps).toEqual(["ask https://b.example"]);
  expect(go.servers).toEqual(["https://a.example"]);
});

describe("one on the list", () => {
  it.each(["https://b.example", "https://B.example:443", "https://B.Example"])(
    "is used as it is written there: %s",
    async (written) => {
      go.servers.push(written);
      // It is private, and says nothing to a stranger.
      go.answers = async () => ({ baraza: false });
      expect(await useAnotherBaraza().known("https://b.example/u/neema")).toBe(true);
      expect(await open("https://b.example/u/neema")).toBe("opened");
      expect(go.steps[0]).toBe(`use ${written}`);
      expect(go.servers).toEqual(["https://a.example", written]);
    },
  );

  it("is not one with another port, or that is not there", async () => {
    const { known } = useAnotherBaraza();
    expect(await known("https://a.example:8443/u/neema")).toBe(false);
    expect(await known("https://b.example/")).toBe(false);
  });
});

describe("what was begun while it was being asked", () => {
  /** Opens one that is slow to answer, and answers once something has happened. */
  async function during(happens: () => void, signal?: AbortSignal, is = true) {
    let answer = (_found: { baraza: boolean }) => {};
    go.answers = () => new Promise((resolve) => (answer = resolve));
    const opening = open("https://slow.example/u/neema", signal);
    await vi.waitFor(() => expect(go.steps).toEqual(["ask https://slow.example"]));
    happens();
    answer({ baraza: is });
    const outcome = await opening;
    expect(go.steps).toEqual(["ask https://slow.example"]);
    expect(go.servers).toEqual(["https://a.example"]);
    return outcome;
  }

  it("is a call, which goes on", async () => {
    expect(await during(() => (calls.value = { r1: {} }))).toBe("busy");
  });

  it("is a file picked for a message", async () => {
    const picked = () => (document.body.innerHTML = "<div data-uploads></div>");
    expect(await during(picked)).toBe("busy");
  });

  it("is nothing, but they closed the scanner", async () => {
    const closing = new AbortController();
    expect(await during(() => closing.abort(), closing.signal)).toBe("stopped");
  });
});

describe("a file sent straight to somebody", () => {
  let changed: (transfer: object) => void;
  let offered: (transfer: object) => void;
  let shown: ReturnType<typeof showComponent>;
  const transfer = { id: "t1", roomId: "r1", filename: "plan.pdf", size: 100, sender: "Neema" };
  const part = vue.defineComponent(
    (_, { slots }) =>
      () =>
        vue.h("button", slots.default?.()),
  );

  beforeEach(async () => {
    vi.stubGlobal("useApi", () => ({
      get: async () => [{ id: "u2" }],
      post: async () => transfer,
    }));
    vi.stubGlobal("useUploadTransfer", () => ({}));
    vi.stubGlobal("useEventListener", () => {});
    vi.stubGlobal(
      "useLiveConnection",
      (on: { onTransferUpdated: typeof changed; onTransferOffered: typeof offered }) => {
        changed = on.onTransferUpdated;
        offered = on.onTransferOffered;
        return {};
      },
    );
    shown = showComponent(
      compileComponent(
        resolve(import.meta.dirname, "../../../../../packages/ui/app/components/TransferHost.vue"),
        {
          "@baraza/types": { isApiError: () => false },
          "lucide-vue-next": new Proxy({}, { get: () => part }),
          "#layers/ui/app/components/ui/button": { Button: part },
          "#layers/ui/app/lib/sizes": { readableSize: String },
        },
      ),
      {},
    );
  });
  afterEach(() => shown.close());

  async function send() {
    const detail = { roomId: "r1", file: new File(["plan"], "plan.pdf") };
    window.dispatchEvent(new CustomEvent("baraza:offer-transfer", { detail }));
    await settled();
    expect(shown.root.textContent).toContain("plan.pdf");
  }

  it("keeps them here while it is under way, and not once it has arrived", async () => {
    await send();
    expect(useUnfinished().unfinished()).toEqual(["fileOnItsWay"]);
    expect(await open("https://b.example/u/neema")).toBe("busy");
    expect(go.steps).toEqual([]);

    changed({ ...transfer, state: "finished" });
    await settled();
    expect(shown.root.textContent).toContain("transfer.delivered");
    expect(useUnfinished().unfinished()).toEqual([]);
    expect(await open("https://b.example/u/neema")).toBe("opened");
  });

  it.each(["declined", "cancelled", "expired", "failed"])("is over once %s", async (state) => {
    await send();
    changed({ ...transfer, state });
    await settled();
    expect(useUnfinished().unfinished()).toEqual([]);
  });

  it("is nothing to lose while it is only offered to them", async () => {
    offered({ ...transfer, state: "offered" });
    await settled();
    expect(shown.root.textContent).toContain("plan.pdf");
    expect(useUnfinished().unfinished()).toEqual([]);
  });
});
