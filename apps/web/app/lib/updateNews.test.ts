import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("#layers/ui/app/components/UpdateNews.vue", () => ({ default: {} }));

const { newsSince } = await import("./updateNews");

/* Whether the baraza has words about the version that is waiting. */

const about = (version: string, en: object = { new: ["Something."] }) => ({
  version,
  date: "2027-01-15",
  en,
  sw: {},
});
const asked = vi.fn();
const answer = (body: unknown) =>
  vi.stubGlobal("fetch", (...request: unknown[]) => {
    asked(...request);
    return Promise.resolve(new Response(typeof body === "string" ? body : JSON.stringify(body)));
  });
const versions = async (running: string) => (await newsSince(running)).map((each) => each.version);

afterEach(() => {
  asked.mockClear();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("what is new since this page's version", () => {
  it("is asked of the baraza, never of the browser's kept copy", async () => {
    answer([about("0.3.0")]);
    await newsSince("0.2.0");
    expect(asked).toHaveBeenCalledWith(
      "/whats-new.json",
      expect.objectContaining({ cache: "no-store" }),
    );
  });

  it("is every version since, compared as numbers", async () => {
    answer([about("0.10.0"), about("0.9.1"), about("0.9.0"), about("0.8.0")]);
    expect(await versions("0.9.0")).toEqual(["0.10.0", "0.9.1"]);
    expect(await versions("0.10.0")).toEqual([]);
  });

  it("leaves out a version that says nothing", async () => {
    answer([about("0.3.0", { new: [], better: null })]);
    expect(await versions("0.2.0")).toEqual([]);
  });

  it.each([
    ["the application's own page", "<!DOCTYPE html><html></html>"],
    ["an object", { version: "0.3.0" }],
    ["a version with no Swahili", [{ version: "0.3.0", date: "2027-01-15", en: {} }]],
    ["a line that is not text", [about("0.3.0", { new: [{ html: "x" }] })]],
    ["a version that is not one", [about("latest")]],
  ])("is refused when the answer is %s", async (_, body) => {
    answer(body);
    await expect(newsSince("0.2.0")).rejects.toThrow();
  });

  it("is not waited for longer than five seconds", async () => {
    const limit = vi.spyOn(AbortSignal, "timeout");
    answer([]);
    await newsSince("0.2.0");
    expect(limit).toHaveBeenCalledWith(5_000);
    expect(asked.mock.calls[0]![1].signal).toBe(limit.mock.results[0]!.value);
  });
});
