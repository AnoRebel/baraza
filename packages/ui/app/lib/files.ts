import type { Attachment, FileGroup, MyFile, SharedFile } from "@baraza/types";
import { FileCode, FileText, Image as ImageIcon, Music, Play } from "lucide-vue-next";

import { inMonth } from "#layers/ui/app/lib/dates";

export { readableSize } from "#layers/ui/app/lib/sizes";

/** Files under the months they were shared in, by the reader's own clock. */
export function byMonth(
  files: SharedFile[],
  locale: string,
  timeZone?: string,
): { month: string; files: SharedFile[] }[] {
  const months: { month: string; files: SharedFile[] }[] = [];
  for (const file of files) {
    const month = inMonth(file.createdAt, locale, timeZone);
    if (months.at(-1)?.month === month) months.at(-1)!.files.push(file);
    else months.push({ month, files: [file] });
  }
  return months;
}

/** Whether a file is drawn as a picture in a grid; anything else is a row. */
const isTile = ({ kind }: SharedFile) => kind === "image" || kind === "video";

/**
 * Files as grids of pictures and lists of rows, in the order they came.
 *
 * One grid for a whole month would be tidier, but a page read later would then
 * add pictures above the rows somebody is reading, and push them down.
 */
export function inRuns(files: SharedFile[]): { tiles: boolean; files: SharedFile[] }[] {
  const runs: { tiles: boolean; files: SharedFile[] }[] = [];
  for (const file of files) {
    const tiles = isTile(file);
    if (runs.at(-1)?.tiles === tiles) runs.at(-1)!.files.push(file);
    else runs.push({ tiles, files: [file] });
  }
  return runs;
}

/**
 * How much space deleting these files gives back, and whether some of them give
 * back none because another copy stays.
 *
 * Copies share their space, so it is counted once, and only when all of them
 * are here. A disappearing file does not say which others are its copies, so
 * one that has any counts for nothing: better to promise too little.
 */
export function spaceFreed(files: MyFile[]): { bytes: number; copiesStay: boolean } {
  const copies = new Map<string, number>();
  let bytes = 0;
  let waiting = 0;
  for (const file of files) {
    if (file.copies <= 1) {
      bytes += file.size;
      continue;
    }
    waiting += 1;
    if (!file.sameFile) continue;
    const here = (copies.get(file.sameFile) ?? 0) + 1;
    copies.set(file.sameFile, here);
    if (here < file.copies) continue;
    bytes += file.size;
    waiting -= here;
  }
  return { bytes, copiesStay: waiting > 0 };
}

/**
 * What to call each file, by ID, told apart from others called the same: by as
 * many of its words as that takes, of which the first is its name, and by a
 * number where none of them differ.
 */
export function toldApart(files: { id: string; words: string[] }[]): Map<string, string> {
  const alike = new Map<string, number>();
  const upTo = (words: string[], count: number) => words.slice(0, count).join(", ");
  const count = (key: string) => alike.set(key, (alike.get(key) ?? 0) + 1);
  for (const { words } of files) words.forEach((_, at) => count(upTo(words, at + 1)));

  const numbered = new Map<string, number>();
  const names = new Map<string, string>();
  for (const { id, words } of files) {
    const enough = words.findIndex((_, at) => alike.get(upTo(words, at + 1)) === 1);
    if (enough >= 0) {
      names.set(id, upTo(words, enough + 1));
      continue;
    }
    const all = upTo(words, words.length);
    const number = (numbered.get(all) ?? 0) + 1;
    numbered.set(all, number);
    names.set(id, `${all}, ${number}`);
  }
  return names;
}

/** The type a file is listed under, as the server decides it. */
export function groupOf({ kind }: Attachment): FileGroup {
  switch (kind) {
    case "image":
      return "photos";
    case "video":
      return "videos";
    case "audio":
      return "audio";
    case "pdf":
    case "document":
    case "markdown":
    case "text":
    case "code":
      return "documents";
    default:
      return "other";
  }
}

/** The icon for a file with no preview, so the type is legible at a glance. */
export function iconFor({ kind }: Attachment) {
  switch (kind) {
    case "image":
      return ImageIcon;
    case "video":
      return Play;
    case "audio":
      return Music;
    case "text":
      return FileCode;
    default:
      return FileText;
  }
}
