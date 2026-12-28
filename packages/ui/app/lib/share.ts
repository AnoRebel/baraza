/*
 * What a code holds, and the picture of one. Loaded with the dialog that shows
 * a code.
 */

/**
 * A page of this baraza as an address that works from anywhere.
 *
 * From the address the server was given, never the page's own: the desktop
 * application's pages have an address only that computer understands. Read as
 * the server reads it, where a bare host is https and this machine is http.
 * Empty where the server was given none.
 */
export function linkHere(canonicalAddress: string | undefined, path: string): string {
  const host = (canonicalAddress ?? "").trim().replace(/\/+$/, "");
  if (!host) return "";
  if (host.includes("://")) return host + path;
  return `${/^(localhost|127\.0\.0\.1)/.test(host) ? "http" : "https"}://${host}${path}`;
}

const cut = (text: string, granularity: "word" | "grapheme") =>
  [...new Intl.Segmenter(undefined, { granularity }).segment(text)].map(({ segment }) => segment);

/** A name in lines that fit, broken between words, or inside one that is too long. */
export function linesOf(text: string, fits: (line: string) => boolean): string[] {
  const lines = [""];
  for (const piece of cut(text.trim(), "word").flatMap((word) =>
    fits(word) ? [word] : cut(word, "grapheme"),
  )) {
    const longer = lines.at(-1)! + piece;
    if (longer === piece || fits(longer.trimEnd())) lines[lines.length - 1] = longer;
    else lines.push(piece.trimStart());
  }
  return lines.map((line) => line.trimEnd()).filter(Boolean);
}

const WIDTH = 1080;
const EDGE = 60;
const LINE = 64;

/**
 * A drawn code as a picture to print or send, with the name under it.
 *
 * Black on white whatever the theme, as the code on screen is, and each square
 * a whole number of pixels, so that its edges stay sharp.
 */
export async function codePicture(code: SVGSVGElement, name: string): Promise<Blob> {
  const squares = code.viewBox.baseVal.width;
  const scale = Math.floor((WIDTH - EDGE * 2) / squares);
  const size = squares * scale;

  const canvas = document.createElement("canvas");
  const context = canvas.getContext("2d")!;
  const font = `600 48px ${getComputedStyle(document.body).fontFamily || "sans-serif"}`;
  context.font = font;
  const lines = linesOf(name, (line) => context.measureText(line).width <= WIDTH - EDGE * 2);

  // Changing its size clears it, and forgets the font.
  canvas.width = WIDTH;
  canvas.height = EDGE + size + lines.length * LINE + EDGE;
  context.fillStyle = "#fff";
  context.fillRect(0, 0, canvas.width, canvas.height);

  context.fillStyle = "#000";
  context.font = font;
  context.textAlign = "center";
  context.textBaseline = "middle";
  lines.forEach((line, at) =>
    context.fillText(line, WIDTH / 2, EDGE + size + (at + 0.5) * LINE, WIDTH - EDGE * 2),
  );

  context.translate(Math.floor((WIDTH - size) / 2), EDGE);
  context.scale(scale, scale);
  context.fill(new Path2D(code.querySelector("path")!.getAttribute("d")!));

  return new Promise((resolve, reject) =>
    canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("no picture"))), "image/png"),
  );
}
