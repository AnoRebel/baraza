import type { Attachment, FileGroup, SharedFile } from "@baraza/types";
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
