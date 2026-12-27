// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

/*
 * Whether a conversation's media downloads by itself.
 *
 * Against a stand-in for the browser's account of its connection, which most
 * browsers do not give at all.
 */

interface Connection {
  type?: string;
  saveData?: boolean;
}

/** The connection the browser reports, and changing it as leaving Wi-Fi does. */
function connectedBy(connection?: Connection) {
  if (!connection) return { change: () => {} };
  const reported = Object.assign(new EventTarget(), connection);
  Object.defineProperty(navigator, "connection", { configurable: true, value: reported });
  return {
    change(now: Connection) {
      Object.assign(reported, now);
      reported.dispatchEvent(new Event("change"));
    },
  };
}

/** The composables as a page just opened has them. */
async function open() {
  vi.resetModules();
  const { useConnection } = await import("./useConnection");
  vi.stubGlobal("useConnection", useConnection);
  const { useMediaLoading } = await import("./useMediaLoading");
  return { ...useMediaLoading(), connection: useConnection() };
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  Reflect.deleteProperty(navigator, "connection");
  vi.unstubAllGlobals();
});

describe("what downloads by itself", () => {
  it("is everything on Wi-Fi", async () => {
    connectedBy({ type: "wifi", saveData: false });
    const { choice, mayLoad, connection } = await open();
    expect(choice.value).toBe("not-mobile");
    expect(mayLoad("kijiwe", "photo")).toBe(true);
    expect(connection.tells.value).toBe(true);
  });

  it.each([{ type: "cellular" }, { type: "wifi", saveData: true }, { saveData: true }])(
    "is nothing by default on %o",
    async (reported) => {
      connectedBy(reported);
      const { mayLoad } = await open();
      expect(mayLoad("kijiwe", "photo")).toBe(false);
      expect(mayLoad(undefined, "photo")).toBe(false);
    },
  );

  it.each([undefined, { saveData: false }, { type: "unknown" }])(
    "is everything where the browser does not say: %o",
    async (reported) => {
      connectedBy(reported);
      const { mayLoad, connection } = await open();
      expect(mayLoad("kijiwe", "photo")).toBe(true);
      expect(connection.tells.value).toBe(false);
    },
  );

  it("follows the connection as it changes", async () => {
    const reported = connectedBy({ type: "wifi" });
    const { mayLoad } = await open();
    reported.change({ type: "cellular" });
    expect(mayLoad("kijiwe", "photo")).toBe(false);
    reported.change({ type: "wifi" });
    expect(mayLoad("kijiwe", "photo")).toBe(true);
  });

  it("is everything with Always, on mobile data too", async () => {
    connectedBy({ type: "cellular" });
    const { choice, mayLoad } = await open();
    choice.value = "always";
    expect(mayLoad("kijiwe", "photo")).toBe(true);
  });

  it("is only what was asked for with Never", async () => {
    connectedBy({ type: "wifi" });
    const { choice, mayLoad, allow } = await open();
    choice.value = "never";
    expect(mayLoad("kijiwe", "photo")).toBe(false);
    allow("photo");
    expect(mayLoad("kijiwe", "photo")).toBe(true);
    expect(mayLoad("kijiwe", "another")).toBe(false);

    // Until the page is opened again; the setting stays.
    const again = await open();
    expect(again.choice.value).toBe("never");
    expect(again.mayLoad("kijiwe", "photo")).toBe(false);
  });
});

describe("a conversation's own choice", () => {
  it("wins over the general one, for that conversation alone", async () => {
    const { choice, forRoom, setForRoom, mayLoad } = await open();
    choice.value = "never";
    setForRoom("kijiwe", "always");
    expect(forRoom("kijiwe")).toBe("always");
    expect(mayLoad("kijiwe", "photo")).toBe(true);
    expect(forRoom("another")).toBeNull();
    expect(mayLoad("another", "photo")).toBe(false);

    const again = await open();
    expect(again.forRoom("kijiwe")).toBe("always");
  });

  it("goes back to the general one when cleared", async () => {
    const { choice, forRoom, setForRoom, mayLoad } = await open();
    setForRoom("kijiwe", "never");
    expect(mayLoad("kijiwe", "photo")).toBe(false);
    setForRoom("kijiwe", null);
    expect(forRoom("kijiwe")).toBeNull();
    expect(mayLoad("kijiwe", "photo")).toBe(true);
    choice.value = "never";
    expect(mayLoad("kijiwe", "photo")).toBe(false);
  });
});

describe("what is stored", () => {
  it("is nothing until somebody chooses", async () => {
    await open();
    expect(localStorage).toHaveLength(0);
  });

  it("counts as the default when it is not one of the three", async () => {
    localStorage.setItem("baraza.media.loading", "sometimes");
    localStorage.setItem("baraza.media.loading.rooms", JSON.stringify({ kijiwe: "sometimes" }));
    connectedBy({ type: "cellular" });
    const { choice, forRoom, mayLoad } = await open();
    expect(choice.value).toBe("not-mobile");
    expect(forRoom("kijiwe")).toBeNull();
    expect(mayLoad("kijiwe", "photo")).toBe(false);
  });

  it.each(["null", "[]", '"never"'])(
    "does no harm as %s in place of conversations",
    async (rooms) => {
      localStorage.setItem("baraza.media.loading.rooms", rooms);
      const { forRoom, setForRoom } = await open();
      expect(forRoom("kijiwe")).toBeNull();
      setForRoom("kijiwe", "never");
      expect(forRoom("kijiwe")).toBe("never");
    },
  );
});
