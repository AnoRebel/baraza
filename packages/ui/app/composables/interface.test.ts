// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, shallowRef, watch, watchEffect } from "vue";

/*
 * The interface preferences: motion, shortcuts and density.
 *
 * What matters is what reaches the document. Every animation in the stylesheet
 * is keyed off `data-motion` on the root element, so a preference that is
 * stored but not applied — or applied but not stored — is one that looks like
 * it works until the next reload.
 */

/**
 * A stand-in for the operating system's reduce-motion setting.
 *
 * jsdom's own matchMedia always gives the same answer. This one can change it,
 * the way somebody flipping the setting in their system would, while the
 * application is open.
 */
function stubSystemMotion(reduce: boolean) {
  const query = Object.assign(new EventTarget(), {
    matches: reduce,
    media: "(prefers-reduced-motion: reduce)",
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
  });

  vi.stubGlobal(
    "matchMedia",
    vi.fn((media: string) =>
      media.includes("prefers-reduced-motion")
        ? query
        : Object.assign(new EventTarget(), { matches: false, media }),
    ),
  );

  return {
    change(now: boolean) {
      query.matches = now;
      query.dispatchEvent(Object.assign(new Event("change"), { matches: now }));
    },
  };
}

/** A fresh copy of the composable, since its state is shared for the whole application. */
async function fresh() {
  vi.resetModules();
  const { useInterfacePreferences } = await import("./useInterfacePreferences");
  return useInterfacePreferences();
}

const root = () => document.documentElement;

describe("the motion preference", () => {
  beforeEach(() => {
    localStorage.clear();
    root().removeAttribute("data-motion");
    root().removeAttribute("data-density");
  });

  afterEach(() => vi.unstubAllGlobals());

  it("follows the operating system when nobody has chosen", async () => {
    stubSystemMotion(false);
    const preferences = await fresh();
    await nextTick();

    expect(preferences.motionPreference.value).toBe("system");
    expect(preferences.motion.value).toBe("full");
    expect(root().getAttribute("data-motion")).toBe("full");
  });

  /*
   * Reduced rather than off: somebody who asked their system for less motion
   * still gets the fade that says something changed, without anything moving
   * across the screen.
   */
  it("reduces motion by default when the operating system asks for less", async () => {
    stubSystemMotion(true);
    const preferences = await fresh();
    await nextTick();

    expect(preferences.motion.value).toBe("reduced");
    expect(root().getAttribute("data-motion")).toBe("reduced");
  });

  it("keeps following the operating system while the application is open", async () => {
    const system = stubSystemMotion(false);
    await fresh();
    await nextTick();
    expect(root().getAttribute("data-motion")).toBe("full");

    system.change(true);
    await nextTick();
    expect(root().getAttribute("data-motion")).toBe("reduced");
  });

  it("lets an explicit choice override the operating system", async () => {
    stubSystemMotion(true);
    const preferences = await fresh();

    preferences.motionPreference.value = "full";
    await nextTick();
    expect(root().getAttribute("data-motion")).toBe("full");

    preferences.motionPreference.value = "off";
    await nextTick();
    expect(root().getAttribute("data-motion")).toBe("off");
  });

  it("remembers the choice for the next visit", async () => {
    stubSystemMotion(false);
    const first = await fresh();
    first.motionPreference.value = "off";
    await nextTick();

    expect(localStorage.getItem("baraza-motion")).toBe("off");

    // A reload: a new copy of everything, reading what was stored.
    root().removeAttribute("data-motion");
    const second = await fresh();
    await nextTick();

    expect(second.motionPreference.value).toBe("off");
    expect(root().getAttribute("data-motion")).toBe("off");
  });

  /*
   * Not written until somebody chooses. A stored "system" would read the same
   * today, and quietly survive a later change to what the default should be.
   */
  it("stores nothing for somebody who has not chosen", async () => {
    stubSystemMotion(false);
    await fresh();
    await nextTick();

    expect(localStorage.getItem("baraza-motion")).toBeNull();
  });

  it("reads an unrecognised stored value as following the system", async () => {
    stubSystemMotion(true);
    localStorage.setItem("baraza-motion", "dazzling");
    const preferences = await fresh();
    await nextTick();

    expect(preferences.motionPreference.value).toBe("system");
    expect(root().getAttribute("data-motion")).toBe("reduced");
  });
});

describe("the other interface preferences", () => {
  beforeEach(() => {
    localStorage.clear();
    stubSystemMotion(false);
  });

  afterEach(() => vi.unstubAllGlobals());

  it("has shortcuts on until somebody turns them off, and remembers that", async () => {
    const first = await fresh();
    expect(first.shortcuts.value).toBe(true);

    first.shortcuts.value = false;
    await nextTick();

    const second = await fresh();
    expect(second.shortcuts.value).toBe(false);
  });

  it("marks the document compact only when compact is chosen", async () => {
    const preferences = await fresh();
    await nextTick();
    expect(root().hasAttribute("data-density")).toBe(false);

    preferences.density.value = "compact";
    await nextTick();
    expect(root().getAttribute("data-density")).toBe("compact");

    preferences.density.value = "comfortable";
    await nextTick();
    expect(root().hasAttribute("data-density")).toBe(false);
  });
});

/*
 * The language, which the module that holds the words is told before it asks
 * for any. Its own cookie said English for everybody, chosen or not.
 */
describe("the language", () => {
  const device = (...languages: string[]) => {
    vi.spyOn(navigator, "languages", "get").mockReturnValue(languages);
    window.dispatchEvent(new Event("languagechange"));
  };
  const setLocale = vi.fn();
  /** What the words on the screen are in, which a switch that fails leaves. */
  const spoken = shallowRef("");
  const switchLocale = vi.fn(async (code: string) => {
    spoken.value = code;
    return true;
  });
  let opened: (() => void)[];
  let arrived: (() => void)[];
  let broken: (() => void)[];
  let failed: { value: unknown };
  let nuxt: { isHydrating: boolean; _middlewareTo?: unknown };
  let page = effectScope();

  async function start(isHydrating = false) {
    // A reload: nothing of the page before is left listening.
    page.stop();
    page = effectScope();
    const preferences = await fresh();
    opened = [];
    arrived = [];
    broken = [];
    failed = { value: undefined };
    nuxt = { isHydrating };
    vi.stubGlobal("useRouter", () => ({
      afterEach: (then: () => void) => arrived.push(then),
      onError: (then: () => void) => broken.push(then),
    }));
    vi.stubGlobal("useError", () => failed);
    vi.stubGlobal("defineNuxtPlugin", (plugin: unknown) => plugin);
    vi.stubGlobal("watch", watch);
    vi.stubGlobal("watchEffect", watchEffect);
    vi.stubGlobal("useInterfacePreferences", () => preferences);
    vi.stubGlobal("useI18nLocale", () => ({ setLocale, locale: spoken }));
    const plugin = (await import("../plugins/interface.client")).default as unknown as {
      enforce: string;
      setup(nuxt: unknown): void;
    };
    // Or the words of another language are fetched first.
    expect(plugin.enforce).toBe("pre");
    page.run(() =>
      plugin.setup(
        Object.assign(nuxt, {
          hooks: { hookOnce: (_: string, then: () => void) => opened.push(then) },
          $getLocale: () => spoken.value,
          $switchLocale: switchLocale,
        }),
      ),
    );
    return preferences;
  }

  beforeEach(() => {
    localStorage.clear();
    spoken.value = "";
    setLocale.mockReset().mockImplementation((code: string) => (spoken.value = code));
    switchLocale.mockClear();
    stubSystemMotion(false);
    document.cookie = "user-locale=en";
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("is the device's from the start, whatever the old cookie says", async () => {
    device("sw-TZ", "en");
    const preferences = await start();
    expect(setLocale).toHaveBeenCalledWith("sw");
    expect(preferences.languagePreference.value).toBe("system");
    await nextTick();
    expect(localStorage.getItem("baraza-language")).toBeNull();
  });

  it("follows a choice at once, keeps it, and stops following the device", async () => {
    device("sw-TZ");
    const preferences = await start();
    preferences.languagePreference.value = "en";
    await nextTick();
    expect(switchLocale).toHaveBeenLastCalledWith("en");
    expect(localStorage.getItem("baraza-language")).toBe("en");

    device("sw-KE");
    await nextTick();
    expect(switchLocale).toHaveBeenCalledTimes(1);

    await start();
    expect(setLocale).toHaveBeenLastCalledWith("en");
  });

  it("goes on following the device", async () => {
    device("en-GB");
    await start();
    device("sw");
    await nextTick();
    expect(switchLocale).toHaveBeenLastCalledWith("sw");
  });

  it("hears of a choice made in another window", async () => {
    device("en-GB");
    await start();
    localStorage.setItem("baraza-language", "sw");
    window.dispatchEvent(
      new StorageEvent("storage", {
        key: "baraza-language",
        newValue: "sw",
        storageArea: localStorage,
      }),
    );
    await nextTick();
    expect(switchLocale).toHaveBeenLastCalledWith("sw");
  });

  it("takes a choice that is nonsense for none", async () => {
    device("sw");
    localStorage.setItem("baraza-language", "klingon");
    const preferences = await start();
    expect(preferences.languagePreference.value).toBe("system");
    expect(setLocale).toHaveBeenCalledWith("sw");
  });

  it("has dates said in the words' language, and not before they have come", async () => {
    device("sw");
    const preferences = await start();
    const { spoken: dates } = await import("../lib/spoken");
    expect(dates.value).toBe("sw");
    switchLocale.mockResolvedValueOnce(false);
    preferences.languagePreference.value = "en";
    await nextTick();
    expect(dates.value).toBe("sw");
    preferences.languagePreference.value = "en";
    await nextTick();
    await nextTick();
    expect(dates.value).toBe("en");
  });

  it("tries again when the same one is asked for, and as somebody moves on", async () => {
    device("en-GB");
    const preferences = await start();
    // The words could not be fetched, or a link was followed while they were.
    switchLocale.mockResolvedValueOnce(false).mockResolvedValueOnce(false);
    preferences.languagePreference.value = "sw";
    await nextTick();
    expect(switchLocale).toHaveBeenCalledTimes(1);

    preferences.languagePreference.value = "sw";
    await nextTick();
    expect(switchLocale).toHaveBeenCalledTimes(2);

    arrived.forEach((then) => then());
    expect(switchLocale).toHaveBeenCalledTimes(3);
    expect(spoken.value).toBe("sw");

    // And no more once it is spoken.
    arrived.forEach((then) => then());
    expect(switchLocale).toHaveBeenCalledTimes(3);
  });

  it("is the last one asked for, when the words of another come after", async () => {
    device("en-GB");
    const preferences = await start();
    let come = () => {};
    switchLocale.mockImplementationOnce(async (code) => {
      await new Promise<void>((then) => (come = then));
      spoken.value = code;
      return true;
    });
    preferences.languagePreference.value = "sw";
    await nextTick();
    preferences.languagePreference.value = "en";
    await nextTick();
    come();
    await vi.waitFor(() => expect(switchLocale).toHaveBeenCalledTimes(2));
    expect(spoken.value).toBe("en");
  });

  it("waits for a page somebody is on their way to", async () => {
    device("fr-FR");
    const preferences = await start();
    nuxt._middlewareTo = {};
    preferences.barazaLanguage.value = "sw";
    await nextTick();
    expect(switchLocale).not.toHaveBeenCalled();

    delete nuxt._middlewareTo;
    arrived.forEach((then) => then());
    expect(switchLocale).toHaveBeenCalledExactlyOnceWith("sw");
  });

  it("does not wait for a page that failed, nor take its error away", async () => {
    device("en-GB");
    const preferences = await start();
    nuxt._middlewareTo = {};
    preferences.languagePreference.value = "sw";
    await nextTick();
    delete nuxt._middlewareTo;
    failed.value = new Error("no page");
    broken.forEach((then) => then());
    expect(switchLocale).not.toHaveBeenCalled();

    failed.value = undefined;
    broken.forEach((then) => then());
    expect(switchLocale).toHaveBeenCalledExactlyOnceWith("sw");
  });

  it("does not wait when the same one is asked for again", async () => {
    device("en-GB");
    const preferences = await start();
    nuxt._middlewareTo = {};
    preferences.languagePreference.value = "sw";
    await nextTick();
    expect(switchLocale).not.toHaveBeenCalled();
    preferences.languagePreference.value = "sw";
    await nextTick();
    expect(switchLocale).toHaveBeenCalledExactlyOnceWith("sw");
  });

  it("is chosen for this visit where nothing can be kept", async () => {
    device("sw-TZ");
    const blocked = vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    vi.spyOn(console, "error").mockImplementation(() => {});
    const preferences = await start();
    expect(setLocale).toHaveBeenCalledWith("sw");
    preferences.languagePreference.value = "en";
    await nextTick();
    expect(switchLocale).toHaveBeenLastCalledWith("en");
    blocked.mockRestore();
  });

  /*
   * Changing it goes to the page that is open once more, which would lose the
   * page somebody asked for if that were still on its way.
   */
  it("waits for the first page before it follows the baraza, and remembers it", async () => {
    device("fr-FR");
    const preferences = await start(true);
    expect(setLocale).toHaveBeenCalledWith("en");
    preferences.barazaLanguage.value = "sw";
    await nextTick();
    expect(switchLocale).not.toHaveBeenCalled();
    opened.forEach((then) => then());
    expect(switchLocale).toHaveBeenLastCalledWith("sw");

    // Known from the start the next time.
    await start();
    expect(setLocale).toHaveBeenLastCalledWith("sw");
  });
});
