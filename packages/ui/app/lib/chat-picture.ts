/*
 * A picture for behind somebody's chats, made ready to send.
 *
 * Always drawn again, however small it is: that turns a phone's photograph the
 * right way up, which the server does not, and leaves out what the file said
 * besides its pixels, such as where it was taken.
 */

/** What can be chosen: what the server takes, none of it moving. */
export const PICTURE_TYPES = ["image/jpeg", "image/png", "image/webp"];

/** The largest file worth opening, in megabytes: beyond this, a phone struggles. */
export const LARGEST_PICTURE = 20;

/** Small enough to arrive in time on a slow line: a megabyte, once sent as text. */
const ENOUGH = 750_000;

/** The longest side and the quality, tried in turn until the result is small enough. */
const TRIES = [
  [2560, 0.85],
  [2560, 0.7],
  [1920, 0.7],
  [1280, 0.6],
] as const;

/** Why a file cannot be used, known before anything is sent. */
export class PictureRefused extends Error {
  constructor(readonly why: "kind" | "size" | "unreadable") {
    super(why);
    this.name = "PictureRefused";
  }
}

/** Whether a PNG or WebP file moves, which its first bytes say. */
export async function moves(file: Blob): Promise<boolean> {
  const bytes = new Uint8Array(await file.slice(0, 1 << 20).arrayBuffer());
  const words = new TextDecoder("latin1").decode(bytes);
  if (words.startsWith("WEBPVP8X", 8)) return (bytes[20]! & 2) !== 0;
  // A PNG says so before its first picture.
  return words.startsWith("PNG", 1) && /acTL|IDAT/.exec(words)?.[0] === "acTL";
}

/** The picture upright, at a sensible size, as a JPEG. */
export async function chatPicture(file: File): Promise<Blob> {
  // One that cannot even be read is found out below.
  const moving = await moves(file).catch(() => false);
  if (moving || !PICTURE_TYPES.includes(file.type)) throw new PictureRefused("kind");
  if (file.size > LARGEST_PICTURE * 1024 * 1024) throw new PictureRefused("size");

  const bitmap = await createImageBitmap(file, { imageOrientation: "from-image" }).catch(() => {
    throw new PictureRefused("unreadable");
  });
  try {
    let drawn: Blob | null = null;
    for (const [side, quality] of TRIES) {
      const scale = Math.min(1, side / Math.max(bitmap.width, bitmap.height));
      const canvas = document.createElement("canvas");
      canvas.width = Math.max(1, Math.round(bitmap.width * scale));
      canvas.height = Math.max(1, Math.round(bitmap.height * scale));
      const context = canvas.getContext("2d");
      if (!context) break;
      // Behind a picture with see-through parts, which a JPEG cannot keep.
      context.fillStyle = "#ffffff";
      context.fillRect(0, 0, canvas.width, canvas.height);
      context.imageSmoothingQuality = "high";
      context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      drawn = await new Promise<Blob | null>((resolve) =>
        canvas.toBlob(resolve, "image/jpeg", quality),
      );
      if (!drawn || drawn.size <= ENOUGH) break;
    }
    if (!drawn) throw new PictureRefused("unreadable");
    return drawn;
  } finally {
    // Holds the whole picture in memory until it is told not to.
    bitmap.close();
  }
}
