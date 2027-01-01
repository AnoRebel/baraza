// @vitest-environment jsdom
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { beforeEach, describe, expect, it, vi } from "vitest";

import { LANGUAGES, PREPAINT_INTERFACE_SCRIPT, resolveLanguage, resolveMotion } from "./interface";

describe("resolving the motion level", () => {
  it("uses an explicit choice whatever the system says", () => {
    for (const choice of ["full", "reduced", "off"] as const) {
      expect(resolveMotion(choice, true)).toBe(choice);
      expect(resolveMotion(choice, false)).toBe(choice);
    }
  });

  it("follows the system otherwise, reducing rather than stopping", () => {
    expect(resolveMotion("system", false)).toBe("full");
    expect(resolveMotion("system", true)).toBe("reduced");
    expect(resolveMotion(null, true)).toBe("reduced");
    expect(resolveMotion("sparkly", false)).toBe("full");
  });
});

describe("deciding the language", () => {
  it("is what somebody chose, whatever anything else says", () => {
    expect(resolveLanguage("en", ["sw-TZ"], "sw")).toBe("en");
    expect(resolveLanguage("sw", ["en-GB"], "en")).toBe("sw");
  });

  it("is otherwise the first of the device's languages that Baraza speaks", () => {
    for (const [device, spoken] of [
      [["sw-TZ", "en"], "sw"],
      [["en-US", "sw"], "en"],
      [["fr-FR", "sw-KE", "en"], "sw"],
      [["fr", "EN"], "en"],
      // Swati, and a language whose name begins as Swahili's does.
      [["ss", "swb"], "en"],
    ] as const) {
      expect(resolveLanguage("system", device, "en"), device.join()).toBe(spoken);
    }
  });

  it("is the baraza's where the device speaks neither, and then English", () => {
    expect(resolveLanguage("system", ["fr-FR", "de"], "sw")).toBe("sw");
    expect(resolveLanguage("system", [], "sw-TZ")).toBe("sw");
    expect(resolveLanguage("system", ["fr-FR"], "fr")).toBe("en");
    expect(resolveLanguage("system", [], undefined)).toBe("en");
    // The device comes first.
    expect(resolveLanguage("system", ["fr", "en"], "sw")).toBe("en");
  });

  it("takes a choice that cannot be read for none", () => {
    for (const nonsense of ["", "fr", "swahili", "SW", "{}", null, undefined, 7]) {
      expect(resolveLanguage(nonsense, ["sw-TZ"], "en"), String(nonsense)).toBe("sw");
    }
  });

  it("knows the languages there are words in", () => {
    const words = readdirSync(join(import.meta.dirname, "..", "..", "locales"));
    expect(words.filter((file) => file.endsWith(".json")).sort()).toEqual(
      LANGUAGES.map((code) => `${code}.json`).sort(),
    );
  });
});

/*
 * The head script, run as the browser runs it.
 *
 * It is a string, so nothing type-checks it; running it is the only way to
 * know it does what the composable would have done.
 */
describe("deciding motion before the first paint", () => {
  function systemReduces(reduce: boolean) {
    vi.stubGlobal("matchMedia", (media: string) => ({
      matches: media.includes("prefers-reduced-motion") && reduce,
      media,
    }));
  }

  beforeEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute("data-motion");
    document.documentElement.removeAttribute("data-density");
  });

  it("applies a stored choice", () => {
    systemReduces(true);
    localStorage.setItem("baraza-motion", "full");
    localStorage.setItem("baraza-density", "compact");
    eval(PREPAINT_INTERFACE_SCRIPT);

    expect(document.documentElement.getAttribute("data-motion")).toBe("full");
    expect(document.documentElement.getAttribute("data-density")).toBe("compact");
  });

  it("follows the system when nothing is stored", () => {
    systemReduces(true);
    eval(PREPAINT_INTERFACE_SCRIPT);
    expect(document.documentElement.getAttribute("data-motion")).toBe("reduced");

    systemReduces(false);
    eval(PREPAINT_INTERFACE_SCRIPT);
    expect(document.documentElement.getAttribute("data-motion")).toBe("full");
  });

  it("leaves the start screen out only for somebody who put it away", () => {
    systemReduces(false);
    const root = document.documentElement;
    localStorage.setItem("baraza-hidden", '["typing"]');
    eval(PREPAINT_INTERFACE_SCRIPT);
    expect(root.hasAttribute("data-splash")).toBe(false);

    localStorage.setItem("baraza-hidden", '["typing","splash"]');
    eval(PREPAINT_INTERFACE_SCRIPT);
    expect(root.getAttribute("data-splash")).toBe("off");
    root.removeAttribute("data-splash");
  });

  it("survives storage that refuses to be read", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    expect(() => eval(PREPAINT_INTERFACE_SCRIPT)).not.toThrow();
    vi.restoreAllMocks();
  });
});

/*
 * "Off" has to mean off.
 *
 * The switch is only as good as the stylesheet's discipline: a looping
 * animation added later without a data-motion selector would keep running for
 * somebody who turned motion off. So every rule that starts an animation in the
 * motion stylesheet is checked for one.
 */
describe("the motion stylesheet", () => {
  const css = readFileSync(
    join(import.meta.dirname, "..", "assets", "css", "motion.css"),
    "utf8",
  ).replace(/\/\*[\s\S]*?\*\//g, "");

  it("only starts an animation under a motion level that allows it", () => {
    const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)];
    const offenders = rules
      .filter(([, , body]) => /(^|;|\s)animation:\s*(?!none)/.test(body!))
      .map(([, selector]) => selector!.trim())
      .filter((selector) => !selector.includes("data-motion"));

    expect(offenders).toEqual([]);
  });

  it("stops everything when motion is off", () => {
    expect(css).toMatch(/:root\[data-motion="off"\] \*/);
    expect(css).toContain("transition-duration: 0.01ms !important");
    expect(css).toContain("animation-iteration-count: 1 !important");
  });

  it("falls back to the system setting before the preference is known", () => {
    expect(css).toMatch(/prefers-reduced-motion: reduce\)\s*\{\s*:root:not\(\[data-motion\]\)/);
  });
});
