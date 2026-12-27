import { describe, expect, it } from "vitest";

import { compareVersions, groupsOf, spokenVersion, upTo } from "./whats-new";

describe("versions", () => {
  it("are compared as numbers", () => {
    expect(compareVersions("0.10.0", "0.9.0")).toBeGreaterThan(0);
    expect(compareVersions("0.3.0", "0.3.1")).toBeLessThan(0);
    expect(compareVersions("1.0.0", "0.99.99")).toBeGreaterThan(0);
    expect(compareVersions("0.3.0", "0.3.0")).toBe(0);
    expect(compareVersions("0.3.0-beta.1", "0.2.0")).toBeGreaterThan(0);
  });

  it("are told of up to the one running, and none after it", () => {
    const all = ["0.10.0", "0.3.1", "0.3.0", "0.2.0"].map((version) => ({ version }));
    expect(upTo(all, "0.3.0").map((each) => each.version)).toEqual(["0.3.0", "0.2.0"]);
  });

  it.each([
    ["0.3.0", "0.3"],
    ["0.3.1", "0.3.1"],
    ["0.10.0", "0.10"],
    ["1.0.0", "1.0"],
  ])("%s is said as %s", (version, said) => {
    expect(spokenVersion(version)).toBe(said);
  });
});

describe("the lines of a version", () => {
  const news = {
    version: "0.3.0",
    date: "2027-01-15",
    en: { new: ["One", "Two"], better: [], fixed: null },
    sw: { new: ["Moja"] },
  };

  it("leave out groups that are empty, null or missing", () => {
    expect(groupsOf(news, "en")).toEqual([{ name: "new", lines: ["One", "Two"] }]);
    expect(groupsOf({ ...news, en: {}, sw: { new: null } }, "sw")).toEqual([]);
  });

  it("are in English where there is no Swahili", () => {
    expect(groupsOf(news, "sw")).toEqual([{ name: "new", lines: ["Moja", "Two"] }]);
    expect(groupsOf({ ...news, sw: { new: ["", "Mbili"] } }, "sw")[0]!.lines).toEqual([
      "One",
      "Mbili",
    ]);
    expect(groupsOf({ ...news, sw: { new: null } }, "sw")[0]!.lines).toEqual(["One", "Two"]);
  });
});
