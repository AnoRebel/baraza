// @vitest-environment jsdom
import { describe, expect, it } from "vitest";

import { chatPicture, moves } from "./chat-picture";

/* Drawing it again needs a browser, and is checked in one. */

const png = (...chunks: string[]) => new Blob([new Uint8Array([0x89]), "PNG\r\n", ...chunks]);
const webp = (kind: string, flags: number) =>
  new Blob([
    new Uint8Array([..."RIFF0000WEBP"].map((letter) => letter.charCodeAt(0))),
    kind,
    new Uint8Array([10, 0, 0, 0, flags]),
  ]);

describe("a picture for behind the chats", () => {
  it.each([
    ["a still PNG", png("IHDR", "IDAT", "acTL"), false],
    ["a moving PNG", png("IHDR", "acTL", "IDAT"), true],
    ["a plain WebP", webp("VP8 ", 2), false],
    ["a still WebP with see-through parts", webp("VP8X", 0x10), false],
    ["a moving WebP", webp("VP8X", 0x12), true],
    ["nothing at all", new Blob([]), false],
  ])("%s", async (_, file, answer) => {
    expect(await moves(file)).toBe(answer);
  });

  it("is refused before it is opened where it cannot be used", async () => {
    const big = new File([new Uint8Array(21 << 20)], "big.jpg", { type: "image/jpeg" });
    await expect(chatPicture(big)).rejects.toMatchObject({ why: "size" });
    for (const type of ["image/gif", "image/svg+xml", "application/pdf", ""])
      await expect(chatPicture(new File(["x"], "x", { type }))).rejects.toMatchObject({
        why: "kind",
      });
  });
});
