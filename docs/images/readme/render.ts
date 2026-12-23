// Renders baraza.html to baraza.gif: 200 frames at 25 fps (the 8 s loop),
// captured with Playwright, encoded by ffmpeg through a generated palette.
//
//   bun docs/images/readme/render.ts
//
// Needs ffmpeg and ImageMagick (magick) on PATH and the Chromium that apps/web's Playwright expects.
import { createRequire } from "node:module";
import { mkdtempSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const here = import.meta.dir;
const require = createRequire(join(here, "../../../apps/web/package.json"));
const { chromium } = require("@playwright/test") as typeof import("@playwright/test");

const FRAMES = 200;
const STEP_MS = 40;
const out = join(here, "baraza.gif");
const frames = mkdtempSync(join(tmpdir(), "baraza-frames-"));

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 800, height: 360 }, deviceScaleFactor: 1 });
await page.goto(`file://${join(here, "baraza.html")}?capture`);
await page.evaluate(() => document.fonts.ready);
for (let i = 0; i < FRAMES; i++) {
  await page.evaluate(
    (ms) => (window as unknown as { seek: (ms: number) => void }).seek(ms),
    i * STEP_MS,
  );
  await page.screenshot({
    path: join(frames, `f${String(i).padStart(3, "0")}.png`),
    omitBackground: true,
  });
}
await browser.close();

const ffmpeg = (...args: string[]) => {
  const r = Bun.spawnSync(["ffmpeg", "-loglevel", "error", "-y", ...args], { stderr: "inherit" });
  if (r.exitCode !== 0) throw new Error(`ffmpeg failed: ${args.join(" ")}`);
};
const input = ["-framerate", "25", "-i", join(frames, "f%03d.png")];
const palette = join(frames, "palette.png");
ffmpeg(...input, "-vf", "palettegen=stats_mode=diff:reserve_transparent=1", palette);
ffmpeg(
  ...input,
  "-i",
  palette,
  "-lavfi",
  "paletteuse=dither=bayer:bayer_scale=4:diff_mode=rectangle:alpha_threshold=128",
  "-loop",
  "0",
  join(frames, "full.gif"),
);
// ffmpeg writes every frame whole once the corners are transparent; ImageMagick
// keeps only what changed, which takes the file from ~10 MB to under 1 MB.
const magick = Bun.spawnSync(["magick", join(frames, "full.gif"), "-layers", "Optimize", out], {
  stderr: "inherit",
});
if (magick.exitCode !== 0) throw new Error("magick -layers Optimize failed");
rmSync(frames, { recursive: true });
console.log(`${out}: ${(statSync(out).size / 1024).toFixed(0)} KiB, ${FRAMES} frames`);
