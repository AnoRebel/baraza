// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ref } from "vue";

/*
 * Which of three sources decides each colour.
 *
 * The order is: what this person chose, then what the operator chose, then
 * what the palette itself carries — and each of the three resolves
 * independently, so somebody may have chosen a palette and left the accent to
 * the operator.
 *
 * This is where the bug was. The operator's accent used to be applied by a
 * watcher that called removeProperty whenever the operator had set none, which
 * wiped a person's own accent every time server information reloaded — a
 * setting that worked until something unrelated refreshed.
 */

const state = new Map<string, { value: unknown }>();

vi.stubGlobal("useState", (key: string, init: () => unknown) => {
  if (!state.has(key)) state.set(key, ref(init()));
  return state.get(key)!;
});
vi.stubGlobal("onMounted", () => {});
vi.stubGlobal("onUnmounted", () => {});
/** What the account holds, nothing where it cannot be asked, and what it was sent. */
let account: { palette: string; mode: string; accent: string } | undefined;
const sent: unknown[] = [];
let asked = 0;
/** What an answer waits for, for the checks where it takes its time. */
let answers: Promise<unknown>;
let save: (choice: unknown) => Promise<unknown>;
vi.stubGlobal("useApi", () => ({
  put: (_: string, choice: unknown) => {
    sent.push(choice);
    return save(choice);
  },
  get: async () => {
    asked++;
    await answers;
    if (!account) throw new TypeError("Failed to fetch");
    return account;
  },
}));
const settled = () => new Promise((resolve) => setTimeout(resolve));

const { useTheme } = await import("./useTheme");

/** What the document ended up carrying. */
function documentState() {
  const root = document.documentElement;
  return {
    palette: root.getAttribute("data-theme"),
    // The pair, since one value cannot serve both appearances.
    accentLight: root.style.getPropertyValue("--accent-light"),
    accentDark: root.style.getPropertyValue("--accent-dark"),
    dark: root.classList.contains("dark"),
  };
}

describe("resolving the colours", () => {
  beforeEach(() => {
    state.clear();
    localStorage.clear();
    account = undefined;
    sent.length = 0;
    asked = 0;
    answers = Promise.resolve();
    save = async () => {};
    document.documentElement.removeAttribute("data-theme");
    document.documentElement.removeAttribute("style");
    document.documentElement.className = "";
  });

  it("takes the operator's defaults when this person has chosen nothing", () => {
    useTheme().settle({ accent: "#b45309", palette: "congrator" }, undefined);

    expect(documentState().palette).toBe("congrator");
    expect(documentState().accentLight).not.toBe("");
  });

  it("prefers this person's choice over the operator's", () => {
    useTheme().settle(
      { accent: "#b45309", palette: "congrator" },
      { palette: "default", mode: "light", accent: "#4f46e5" },
    );

    // The default palette is the absence of the attribute, so choosing it
    // explicitly has to clear the operator's — not leave theirs in place.
    expect(documentState().palette).toBeNull();
    expect(documentState().accentLight).not.toBe("");
  });

  /*
   * A second choice in one session. The account's copy was read once, at
   * startup, and outranked everything chosen afterwards: somebody who had
   * saved Warm and chose Cool saw Warm come back as soon as anything settled
   * again. Choosing has to update that copy too.
   */
  it("keeps a palette chosen after the account's was read", () => {
    const theme = useTheme();
    const mine = state.get("appearance-mine")!;
    mine.value = { palette: "congrator", mode: "", accent: "" };
    theme.settle({}, mine.value as never);
    expect(documentState().palette).toBe("congrator");

    theme.setPalette("default");
    theme.settle({}, mine.value as never);

    expect(documentState().palette).toBeNull();
  });

  /*
   * The bug, as a test. An operator with no accent set must not clear one this
   * person chose — an empty value from the operator means "I have no opinion",
   * not "use none".
   */
  it("does not let an unset operator accent clear this person's", () => {
    const theme = useTheme();
    theme.settle({}, { palette: "", mode: "", accent: "#4f46e5" });

    expect(documentState().accentLight).not.toBe("");

    // And again, as happens whenever server information reloads.
    theme.settle({}, { palette: "", mode: "", accent: "#4f46e5" });

    expect(documentState().accentLight).not.toBe("");
  });

  /*
   * The head script draws what this browser remembers before the application
   * is there. Putting the operator's in its place until the account answered
   * changed the page's colour twice while it opened, and for good where nobody
   * was signed in.
   */
  it("keeps what this browser remembers until the account answers", () => {
    localStorage.setItem("baraza-palette", "congrator");
    localStorage.setItem("baraza-accent", "#4f46e5");
    const theme = useTheme();

    theme.settle({ palette: "default", accent: "" }, undefined);
    expect(documentState().palette).toBe("congrator");
    expect(documentState().accentLight).not.toBe("");

    theme.settle({ palette: "default", accent: "" }, { palette: "", mode: "", accent: "" });
    expect(documentState().palette).toBeNull();
    expect(documentState().accentLight).toBe("");
  });

  /*
   * The account's answer never came: the choices this browser remembers are
   * still theirs, and pressing Light is not a reason to lose the other two.
   */
  it("keeps the remembered colours when only light or dark is chosen", async () => {
    localStorage.setItem("baraza-palette", "congrator");
    localStorage.setItem("baraza-accent", "#4f46e5");
    const theme = useTheme();
    const settle = () =>
      theme.settle({ palette: "default" }, state.get("appearance-mine")!.value as never);
    settle();

    theme.set("light");
    await settled();
    settle();

    expect(documentState().palette).toBe("congrator");
    expect(documentState().accentLight).not.toBe("");
    // Nothing is known to put beside it, so nothing is sent.
    expect(sent).toEqual([]);
  });

  it("asks what the account holds before saving one choice over all three", async () => {
    account = { palette: "congrator", mode: "", accent: "#4f46e5" };
    useTheme().set("light");
    await settled();

    expect(sent).toEqual([{ palette: "congrator", mode: "light", accent: "#4f46e5" }]);
    // And the next start opens in them.
    expect(localStorage.getItem("baraza-palette")).toBe("congrator");
    expect(localStorage.getItem("baraza-accent-pair")).toContain("oklch");
  });

  it("does not let a late answer undo a choice made meanwhile", async () => {
    account = { palette: "congrator", mode: "", accent: "#4f46e5" };
    const theme = useTheme();
    void theme.ask();
    theme.setAccent("");
    theme.setPalette("default");
    await settled();

    expect(asked, "one question, however many are waiting for it").toBe(1);
    expect(sent.at(-1)).toEqual({ palette: "default", mode: "", accent: "" });
    expect(localStorage.getItem("baraza-accent")).toBeNull();
  });

  it("ends on the last of two quick choices, and saves nothing older after it", async () => {
    account = { palette: "", mode: "", accent: "#4f46e5" };
    let answer!: () => void;
    answers = new Promise<void>((resolve) => (answer = resolve));
    // The account takes as long over each as it likes, the first the longest.
    const saved: unknown[] = [];
    save = async (choice) => {
      await new Promise((resolve) => setTimeout(resolve, sent.length === 1 ? 20 : 0));
      saved.push(choice);
    };
    const theme = useTheme();
    theme.setPalette("congrator");
    theme.set("light");
    answer();
    await settled();
    theme.set("dark");
    theme.setPalette("default");
    theme.setPalette("congrator");

    await vi.waitFor(() =>
      expect(saved.at(-1)).toEqual({ palette: "congrator", mode: "dark", accent: "#4f46e5" }),
    );
    await new Promise((resolve) => setTimeout(resolve, 40));
    expect(saved.at(-1)).toEqual({ palette: "congrator", mode: "dark", accent: "#4f46e5" });
    expect(state.get("appearance-mine")!.value).toEqual(saved.at(-1));
    expect(localStorage.getItem("baraza-palette")).toBe("congrator");
  });

  it("saves the last choice though the one before it was refused, and keeps it if it is too", async () => {
    account = { palette: "", mode: "", accent: "" };
    save = async () => {
      throw new TypeError("Failed to fetch");
    };
    const theme = useTheme();
    await theme.ask();
    theme.setPalette("congrator");
    theme.set("dark");
    await settled();

    expect(sent.at(-1)).toEqual({ palette: "congrator", mode: "dark", accent: "" });
    expect(state.get("appearance-mine")!.value).toEqual(sent.at(-1));
    // What was refused goes along with whatever is chosen next.
    save = async () => {};
    theme.setAccent("#4f46e5");
    await settled();
    expect(sent.at(-1)).toEqual({ palette: "congrator", mode: "dark", accent: "#4f46e5" });
  });

  it("sends what could not be sent before, once the account can be asked", async () => {
    const theme = useTheme();
    theme.setPalette("congrator");
    await settled();
    expect(sent).toEqual([]);

    account = { palette: "bloom", mode: "", accent: "" };
    theme.set("dark");
    await settled();
    expect(sent.at(-1)).toEqual({ palette: "congrator", mode: "dark", accent: "" });
  });

  it("does not give one person's choice, or their answer, to the next", async () => {
    account = { palette: "", mode: "", accent: "#4f46e5" };
    let answer!: () => void;
    answers = new Promise<void>((resolve) => (answer = resolve));
    const theme = useTheme();
    state.get("auth.user")!.value = { id: "amina" };
    theme.setPalette("congrator");

    state.get("auth.user")!.value = { id: "juma" };
    theme.forget();
    answer();
    await settled();

    expect(sent).toEqual([]);
    expect(state.get("appearance-mine")!.value).toBeUndefined();
    account = { palette: "", mode: "", accent: "" };
    theme.set("light");
    await settled();
    expect(sent).toEqual([{ palette: "", mode: "light", accent: "" }]);
  });

  it("opens the next start in the account's light or dark, where it has one", async () => {
    localStorage.setItem("baraza-theme", "light");
    account = { palette: "", mode: "", accent: "" };
    await useTheme().ask();
    expect(localStorage.getItem("baraza-theme")).toBe("light");

    useTheme().forget();
    account = { palette: "", mode: "dark", accent: "" };
    await useTheme().ask();
    expect(localStorage.getItem("baraza-theme")).toBe("dark");
  });

  it("clears the accent only when nobody has set one", () => {
    const theme = useTheme();
    theme.settle({ accent: "#b45309" }, undefined);
    expect(documentState().accentLight).not.toBe("");

    theme.settle({}, { palette: "", mode: "", accent: "" });
    expect(documentState().accentLight).toBe("");
  });

  /* Each of the three independently: a person who chose a palette and left the
     accent alone should keep the operator's accent. */
  it("resolves each choice on its own", () => {
    useTheme().settle(
      { accent: "#b45309", palette: "default" },
      { palette: "congrator", mode: "", accent: "" },
    );

    expect(documentState().palette).toBe("congrator");
    expect(documentState().accentLight).not.toBe("");
  });

  /*
   * A choice made in this session survives server information arriving.
   *
   * The bug this replaces: resolving to "default" when neither the person's
   * stored choice nor the operator had one, which undid a palette chosen a
   * moment earlier. On the desktop client, where there may be no server at
   * all, it happened immediately and made the palette buttons appear dead.
   */
  it("does not undo a palette chosen in this session", () => {
    const theme = useTheme();

    theme.setPalette("congrator");
    expect(documentState().palette).toBe("congrator");

    // Server information arriving, with nothing to say about the palette.
    theme.settle({}, undefined);

    expect(
      documentState().palette,
      "a palette chosen a moment ago was reset by an unrelated refresh",
    ).toBe("congrator");
  });

  /*
   * The same thing, against the branding a real server actually sends.
   *
   * An operator who has chosen no palette is still reported as having
   * "default", because that is the name of the palette the stylesheet ships —
   * there is no value meaning "no opinion". So the previous test, which passed
   * an empty operator, never met the case that broke: a person clicked "Warm",
   * the attribute was set, and the next run of the appearance watcher resolved
   * the operator's "default" over the top of it within the same tick. What the
   * person saw was a toggle that did nothing.
   */
  it("does not let the operator's default undo a palette chosen in this session", () => {
    const theme = useTheme();

    theme.setPalette("congrator");
    expect(documentState().palette).toBe("congrator");

    // What a server with no palette configured actually reports.
    theme.settle({ palette: "default" }, { palette: "", mode: "", accent: "" });

    expect(
      documentState().palette,
      "the operator's default was applied over a choice made a moment ago",
    ).toBe("congrator");
  });

  /*
   * Light or dark is the one the operator has no say in: it is a property of
   * the room somebody is sitting in, not of the instance they are using.
   */
  it("lets nobody but this person decide light or dark", () => {
    useTheme().settle({ palette: "congrator" }, { palette: "", mode: "dark", accent: "" });

    expect(documentState().dark).toBe(true);
  });

  /* A value the server should not have sent, which a program could still put
     there — the client refuses it rather than setting an attribute that
     selects no rules. */
  it("ignores a palette it does not have", () => {
    useTheme().settle({ palette: "chartreuse" }, { palette: "vermilion", mode: "", accent: "" });

    expect(documentState().palette).toBeNull();
  });
});
