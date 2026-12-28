// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, nextTick, ref, watch } from "vue";

import { ApiError, type ChatLook } from "@baraza/types";
import { UNCHOSEN } from "#layers/ui/app/lib/chat-look";
import { forgetColours } from "#layers/ui/app/lib/theme";

/*
 * How somebody's own chats look: what this browser keeps, what the account is
 * told, and whose it is.
 */

const state = new Map<string, { value: unknown }>();
vi.stubGlobal("useState", (key: string, init: () => unknown) => {
  if (!state.has(key)) state.set(key, ref(init()));
  return state.get(key)!;
});
vi.stubGlobal("computed", computed);
vi.stubGlobal("watch", watch);
vi.stubGlobal("useMediaUrl", () => (path: string) => path);

/** What the account holds, nothing where it cannot be reached. */
let account: ChatLook | undefined;
/** Every look and picture it was sent, and every picture it was told to delete. */
const sent: ChatLook[] = [];
const pictures: string[] = [];
let removed = 0;
/** What an answer waits for, for the checks where it takes its time. */
let answers: Promise<unknown>;
let save: (look: ChatLook) => Promise<unknown>;

const reached = async () => {
  await answers;
  if (!account) throw new TypeError("Failed to fetch");
  return account;
};
vi.stubGlobal("useApi", () => ({
  get: async () => ({ ...(await reached()) }),
  put: async (path: string, body: ChatLook & { image: string }) => {
    if (path.endsWith("/chat-background")) {
      const held = await reached();
      if (body.image === btoa("broken")) throw refusal();
      pictures.push(body.image);
      held.picture = `/api/me/chat-background/${pictures.length}`;
      return { url: held.picture };
    }
    sent.push(body);
    await save(body);
    account = { ...body, picture: account?.picture ?? "" };
  },
  delete: async () => {
    const held = await reached();
    removed++;
    held.picture = "";
  },
}));
const refusal = () => new ApiError({ code: "invalid", message: "no" }, 400);

/** Pictures the browser was asked to load, and whether each can be. */
let loads: (address: string) => Promise<void>;
vi.stubGlobal(
  "Image",
  class {
    src = "";
    decode() {
      return loads(this.src);
    }
  },
);

const { useChatLook } = await import("./useChatLook");
const settled = () => new Promise((resolve) => setTimeout(resolve, 5));
const kept = () => localStorage.getItem("baraza-chats") ?? "";
const signIn = (id: string | undefined) => {
  if (!state.has("auth.user")) state.set("auth.user", ref(null));
  state.get("auth.user")!.value = id ? { id } : null;
};

/** The page opened again, by whoever is signed in. */
function openAgain() {
  const { value } = state.get("auth.user")!;
  state.clear();
  state.set("auth.user", ref(value));
}

beforeEach(() => {
  state.clear();
  localStorage.clear();
  account = { ...UNCHOSEN };
  sent.length = pictures.length = removed = 0;
  answers = Promise.resolve();
  save = async () => {};
  loads = async () => {};
  signIn("amina");
});

describe("how somebody's own chats look", () => {
  it("draws nothing where nothing was chosen", async () => {
    const { drawn, look } = useChatLook();
    await settled();
    expect(drawn.value).toEqual({});
    expect(look.value).toEqual(UNCHOSEN);
    expect(sent).toEqual([]);
  });

  it("opens in the kept look at once, and then in the account's", async () => {
    account = { ...UNCHOSEN, mine: "#14213d" };
    useChatLook();
    await settled();

    openAgain();
    account.mine = "#3a0ca3";
    const { look, drawn } = useChatLook();
    expect(look.value.mine).toBe("#14213d");
    expect(drawn.value).toHaveProperty("data-chat-mine");
    await settled();
    expect(look.value.mine).toBe("#3a0ca3");
  });

  it("ends on the last of two quick choices, and saves nothing older after it", async () => {
    account = { ...UNCHOSEN, others: "#ffe4b5" };
    let answer!: () => void;
    answers = new Promise<void>((resolve) => (answer = resolve));
    save = async () => {
      await new Promise((resolve) => setTimeout(resolve, sent.length === 1 ? 20 : 0));
    };
    const { set, look } = useChatLook();
    set({ mine: "#ff0000" });
    set({ mine: "#00ff00" });
    expect(look.value.mine, "drawn before anybody answers").toBe("#00ff00");
    answer();
    await settled();
    set({ mine: "#0000ff" });
    set({ mine: "#14213d" });

    await vi.waitFor(() => expect(account!.mine).toBe("#14213d"));
    await settled();
    expect(sent.map((each) => each.mine)).toEqual(["#00ff00", "#14213d"]);
    // What was not chosen here is what the account held.
    expect(account!.others).toBe("#ffe4b5");
    expect(JSON.parse(kept())).toMatchObject({ who: "amina", held: account, unsent: {} });
  });

  it("sends a choice the page was closed on, over what the account had", async () => {
    save = () => new Promise(() => {});
    useChatLook().set({ mine: "#14213d" });
    await settled();
    // Closed here, and the request with it.
    openAgain();
    account = { ...UNCHOSEN, mine: "#ff0000", others: "#ffe4b5" };
    sent.length = 0;
    save = async () => {};

    const { look } = useChatLook();
    await settled();
    expect(look.value).toMatchObject({ mine: "#14213d", others: "#ffe4b5" });
    expect(account).toMatchObject({ mine: "#14213d", others: "#ffe4b5" });
    openAgain();
    useChatLook();
    await settled();
    expect(sent, "sent once and settled").toHaveLength(1);
  });

  it("goes back to what the account holds when it refuses a choice", async () => {
    account = { ...UNCHOSEN, background: "pattern", pattern: "dots" };
    save = async () => {
      throw refusal();
    };
    const { look, set } = useChatLook();
    set({ background: "picture" });
    await settled();
    expect(look.value.background).toBe("pattern");
    expect(sent).toHaveLength(1);
    expect(kept()).not.toContain('picture":"picture');
  });

  it("keeps the kept look where the account cannot be reached", async () => {
    account = { ...UNCHOSEN, mine: "#14213d" };
    useChatLook();
    await settled();
    openAgain();
    account = undefined;
    const { look, set } = useChatLook();
    await settled();
    expect(look.value.mine).toBe("#14213d");
    set({ others: "#ffe4b5" });
    await settled();
    expect(look.value).toMatchObject({ mine: "#14213d", others: "#ffe4b5" });

    account = { ...UNCHOSEN };
    window.dispatchEvent(new Event("online"));
    await settled();
    expect(account.others).toBe("#ffe4b5");
  });
});

describe("whose they are", () => {
  it("forgets the colours and the picture on signing out, and gives them to nobody", async () => {
    account = { ...UNCHOSEN, mine: "#14213d", background: "picture", picture: "/amina" };
    const first = useChatLook();
    await settled();
    expect(first.drawn.value).toHaveProperty("data-chat-ground", "picture");

    // What signing out does, in the order it does it.
    forgetColours();
    signIn(undefined);
    expect(first.drawn.value, "at once, not once a watcher has run").toEqual({});
    expect(kept()).toBe("");

    account = { ...UNCHOSEN, background: "picture", picture: "/juma" };
    let load!: () => void;
    loads = () => new Promise((resolve) => (load = resolve));
    signIn("juma");
    const next = useChatLook();
    expect(next.look.value).toEqual(UNCHOSEN);
    await settled();
    expect(next.drawn.value, "Juma's picture has not loaded, and Amina's is not his").toEqual({});
    load();
    await settled();
    expect(next.drawn.value.style!["--chat-picture"]).toBe('url("/juma")');
  });

  it("does not take what another person left in this browser", async () => {
    account = undefined;
    localStorage.setItem(
      "baraza-chats",
      JSON.stringify({ who: "amina", held: { ...UNCHOSEN, mine: "#14213d" }, unsent: {} }),
    );
    signIn("juma");
    expect(useChatLook().look.value).toEqual(UNCHOSEN);
  });

  it("neither keeps nor sends an answer or a choice after its owner has left", async () => {
    account = { ...UNCHOSEN, mine: "#14213d" };
    let answer!: () => void;
    answers = new Promise<void>((resolve) => (answer = resolve));
    useChatLook().set({ others: "#ffe4b5" });
    forgetColours();
    signIn(undefined);
    answer();
    await settled();
    expect(kept()).toBe("");
    expect(sent).toEqual([]);
  });
});

describe("the picture", () => {
  const picture = (bytes: string) => new Blob([bytes]);

  it("is put on the ground once it has loaded, and never where it cannot be", async () => {
    let load!: () => void;
    loads = () => new Promise((resolve) => (load = resolve));
    const { setPicture, drawn, look } = useChatLook();
    await setPicture(picture("one"));
    expect(pictures).toEqual([btoa("one")]);
    expect(look.value).toMatchObject({
      background: "picture",
      picture: "/api/me/chat-background/1",
    });
    await nextTick();
    expect(drawn.value).toEqual({});
    load();
    await settled();
    expect(drawn.value).toHaveProperty("data-chat-ground", "picture");
    expect(account!.background).toBe("picture");

    // The next stays out until it is there, and the one before until then.
    await setPicture(picture("two"));
    await settled();
    expect(drawn.value.style!["--chat-picture"]).toContain("/1");
    load();
    await settled();
    expect(drawn.value.style!["--chat-picture"]).toContain("/2");

    openAgain();
    loads = async () => {
      throw new Error("404");
    };
    const again = useChatLook();
    await settled();
    expect(again.drawn.value).toEqual({});
  });

  it("leaves what was there when one is refused, and says so", async () => {
    account = { ...UNCHOSEN, background: "picture", picture: "/before" };
    const { setPicture, look } = useChatLook();
    await expect(setPicture(picture("broken"))).rejects.toBeInstanceOf(ApiError);
    expect(look.value).toMatchObject({ background: "picture", picture: "/before" });
  });

  it("does not come back over what was chosen while it was being sent", async () => {
    let answer!: () => void;
    answers = new Promise<void>((resolve) => (answer = resolve));
    const { setPicture, set, look } = useChatLook();
    const sending = setPicture(picture("one"));
    set({ background: "pattern", pattern: "dots" });
    answer();
    await sending;
    await settled();
    expect(look.value.background).toBe("pattern");
    expect(account!.background).toBe("pattern");
  });

  it("goes with everything else on going back to the normal look, even while being sent", async () => {
    const { setPicture, set, reset, look, drawn } = useChatLook();
    set({ mine: "#14213d", strength: 90 });
    const sending = setPicture(picture("one"));
    const going = reset();
    await Promise.all([sending, going]);
    await settled();
    expect(removed).toBe(1);
    expect(look.value).toEqual(UNCHOSEN);
    expect(drawn.value).toEqual({});
    expect(account).toEqual(UNCHOSEN);
  });

  it("tells whoever keeps files which one is in use", async () => {
    const heard: string[] = [];
    const hear = (event: Event) => heard.push((event as CustomEvent<string>).detail);
    window.addEventListener("baraza:chat-picture", hear);
    const { setPicture, removePicture, look } = useChatLook();
    await settled();
    await setPicture(picture("one"));
    await removePicture();
    window.removeEventListener("baraza:chat-picture", hear);
    expect(heard).toEqual(["", "/api/me/chat-background/1", ""]);
    expect(look.value).toMatchObject({ background: "", picture: "" });
  });
});
