import type { SharedFile } from "@baraza/types";
import { describe, expect, it } from "vitest";

import { dayOfMonth } from "./dates";
import { byMonth, inRuns, readableSize } from "./files";

function file(id: string, createdAt: string): SharedFile {
  return { id, createdAt } as SharedFile;
}

const months = (files: SharedFile[], locale: string, timeZone: string) =>
  byMonth(files, locale, timeZone).map(({ month, files }) => [month, files.map(({ id }) => id)]);

describe("files by month", () => {
  // 00:30 on 1 December in Dar es Salaam, and still 30 November in London.
  const justAfterMidnight = file("a", "2026-11-30T21:30:00Z");
  const justBefore = file("b", "2026-11-30T20:59:00Z");

  it("puts a file in the month it was where the reader is", () => {
    expect(months([justAfterMidnight, justBefore], "en", "Africa/Dar_es_Salaam")).toEqual([
      ["December 2026", ["a"]],
      ["November 2026", ["b"]],
    ]);
    expect(months([justAfterMidnight, justBefore], "en", "Europe/London")).toEqual([
      ["November 2026", ["a", "b"]],
    ]);
  });

  it("names the month in the reader's language", () => {
    expect(months([justAfterMidnight], "sw", "Africa/Dar_es_Salaam")).toEqual([
      ["Desemba 2026", ["a"]],
    ]);
  });

  it("keeps the same month of two years apart, and the order it was given", () => {
    const files = [
      file("new", "2026-12-20T09:00:00Z"),
      file("newer", "2026-12-02T09:00:00Z"),
      file("old", "2025-12-20T09:00:00Z"),
    ];
    expect(months(files, "en", "UTC")).toEqual([
      ["December 2026", ["new", "newer"]],
      ["December 2025", ["old"]],
    ]);
  });

  it("has no months without files", () => {
    expect(byMonth([], "en")).toEqual([]);
  });

  it("says the day of a file by the same clock", () => {
    expect(dayOfMonth(justAfterMidnight.createdAt, "en", "Africa/Dar_es_Salaam")).toBe("1 Dec");
    expect(dayOfMonth(justAfterMidnight.createdAt, "sw", "Africa/Dar_es_Salaam")).toBe("1 Des");
  });
});

describe("how files are laid out", () => {
  it("puts neighbouring pictures together without changing the order", () => {
    const kinds = ["image", "video", "pdf", "audio", "image"] as const;
    const files = kinds.map((kind, index) => ({ ...file(`${index}`, ""), kind }));
    expect(inRuns(files).map(({ tiles, files }) => [tiles, files.map(({ id }) => id)])).toEqual([
      [true, ["0", "1"]],
      [false, ["2", "3"]],
      [true, ["4"]],
    ]);
  });
});

describe("a file's size", () => {
  it("is in the unit somebody reads it in", () => {
    expect(readableSize(0)).toBe("0 B");
    expect(readableSize(1023)).toBe("1023 B");
    expect(readableSize(240 * 1024)).toBe("240 KB");
    expect(readableSize(4.3 * 1024 ** 2)).toBe("4.3 MB");
    expect(readableSize(1.2 * 1024 ** 3)).toBe("1.20 GB");
  });
});
