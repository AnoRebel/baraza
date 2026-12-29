#!/usr/bin/env bun
/**
 * What a browser must fetch before this application is usable.
 *
 * A budget rather than a measurement: the number only means something if
 * exceeding it stops the build. Payload growth is never one decision anybody
 * would defend — it is thirty small ones nobody noticed, and this is the thing
 * that makes somebody notice.
 *
 * Measured gzipped, because that is what actually crosses the wire, and from
 * the built output rather than a bundler's report — the report is what a tool
 * believes and the output is what people download.
 *
 * And, since it reads that output anyway, that the service worker in it starts.
 */

import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { runInNewContext } from "node:vm";
import { gzipSync } from "node:zlib";

const OUTPUT = ".output/public";
const SHELL = join(OUTPUT, "index.html");

/*
 * The budgets, in kilobytes of gzipped transfer.
 *
 * Blocking is what the browser must have before it can render anything —
 * somebody on a slow connection watches a blank page for exactly this long.
 * Prefetched is fetched at idle priority for pages nobody has opened yet: it
 * costs data but not waiting, so it gets its own, looser, limit.
 *
 * Set above today's figures with room to work in, and low enough that a
 * careless import is caught. Raising one should be a decision somebody makes
 * on purpose, in a commit that says why.
 */
const BUDGETS = {
  /*
   * Raised from 175 when internationalisation was added, which put 23 KB of
   * runtime into every first visit.
   *
   * Paid deliberately. This is a tool for a community that speaks Swahili, and
   * an interface that can only address them in English is a worse thing to
   * ship than a slower one. The room above today's figure is for the work
   * still to come rather than for further growth to go unnoticed.
   *
   * Raised again, from 200 and 70, when integrations, the directory and
   * projects arrived together: each put a little into what every page already
   * holds — the sidebar's entries, the notification kinds, the chat room's
   * link from a message to its issue — and none was one import to move. The
   * room left is about one more feature's worth, on purpose.
   *
   * And to 222 for calls, which every page must be able to receive: the live
   * connection's ring handling and the hook that loads the call host. The
   * call window, the incoming-call window and everything that places a call
   * load only on servers that offer calls, after the page.
   *
   * And to 223 for the appearance choices every page has to apply before it
   * draws anything: high contrast, solid or frosted glass, the parts of the
   * interface somebody has put away, and fetching a Crystal Neuo material's
   * stylesheet when one is chosen. The materials themselves — six of them in
   * light and dark, and their faces — load only for somebody who chose one.
   *
   * And to 224 for media and files. Most of it is VueUse, which is one module
   * and so arrives whole, with what only the conversation and the lists of
   * files call: following the scroll, sizes, what is in sight. The rest is
   * needed at once: clearing what was kept for reading offline before anybody
   * else is shown a page, and hearing that a file was deleted. The lists of
   * files and the viewer load with the pages that show them.
   *
   * And to 227 for what people see while Baraza opens: the two speech bubbles
   * and "Karibu barazani", with the letters those words are drawn in. It has
   * to be in the page itself, because it is there for the wait before anything
   * else has arrived. The rest is keeping each person's own colours, so that
   * it opens in them and the next person at the same computer does not.
   *
   * And to 228 for leaving that out, for somebody who would rather not see it:
   * the choice has to be read before the page draws anything.
   *
   * And down to 170 and 55, the first time either has been lowered. The date
   * picker had been in every first visit for the two dialogs that show a
   * calendar, 65 KB with its styles, and the form for a new channel had been
   * fetched ahead for everybody. Both now come when somebody opens them.
   * Lowered with them, so that what was won is not spent by accident: the room
   * left is for the features still to come.
   */
  blocking: 170,
  prefetched: 55,
};

/** Gzipped size in kilobytes, or zero for something that is not there. */
function transferred(path: string): number {
  const full = join(OUTPUT, path.replace(/^\//, ""));
  if (!existsSync(full)) return 0;

  return gzipSync(readFileSync(full), { level: 9 }).length / 1024;
}

function matchAll(html: string, pattern: RegExp): string[] {
  return [...html.matchAll(pattern)].map((match) => match[1]!);
}

/**
 * What is wrong with the built service worker, or nothing.
 *
 * One that throws as it is read is never installed, and nobody is told: a new
 * visitor has no notifications and nothing offline, and somebody who has an
 * older worker stays on that version. So it is read here as a browser reads
 * it, with stand-ins for the little it touches before anything happens.
 */
function wrongWithWorker(): string | undefined {
  const worker = readFileSync(join(OUTPUT, "sw.js"), "utf8");
  const kept = [...worker.matchAll(/\{[^{}]*"?url"?:"[^{}]*\}/g)].map(([entry]) => entry);
  const entry = (url: string) => kept.find((each) => each.includes(`"${url}"`));

  if (!entry("/")) return 'It does not keep the application\'s own page, "/".';
  if (/revision"?:null/.test(entry("_nuxt/builds/latest.json") ?? "revision:null")) {
    return "It keeps _nuxt/builds/latest.json without a revision, and so the first one for good.";
  }

  const nothing = () => {};
  const scope = {
    URL,
    Request,
    Response,
    Headers,
    console,
    setTimeout,
    location: new URL("https://baraza.example/sw.js"),
    registration: { scope: "https://baraza.example/" },
    addEventListener: nothing,
  };
  try {
    runInNewContext(worker, { ...scope, self: scope });
  } catch (cause) {
    return `It cannot start: ${String(cause)}`;
  }
}

function main() {
  if (!existsSync(SHELL)) {
    console.error(`No build to measure at ${SHELL}. Run the build first.`);
    process.exit(1);
  }

  const wrong = wrongWithWorker();
  if (wrong) {
    console.error(`The service worker would not work. ${wrong}`);
    process.exit(1);
  }

  const html = readFileSync(SHELL, "utf8");

  /*
   * Everything the shell needs before it can run: the stylesheet, the entry
   * script, and the modules preloaded alongside it.
   */
  const blocking = new Set([
    ...matchAll(html, /rel="modulepreload"[^>]*href="([^"]+)"/g),
    ...matchAll(html, /rel="stylesheet"[^>]*href="([^"]+)"/g),
    ...matchAll(html, /<script[^>]*src="([^"]+)"/g),
  ]);

  // Asked for on the side, for pages nobody has opened yet.
  const prefetched = new Set(matchAll(html, /rel="prefetch"[^>]*href="([^"]+)"/g));

  if (blocking.size === 0) {
    console.error("Found nothing blocking in the shell, which cannot be right.");
    process.exit(1);
  }

  const shellSize = gzipSync(Buffer.from(html), { level: 9 }).length / 1024;
  const sizes = {
    blocking: [...blocking].reduce((total, path) => total + transferred(path), shellSize),
    prefetched: [...prefetched].reduce((total, path) => total + transferred(path), 0),
  };

  let exceeded = false;

  for (const [what, budget] of Object.entries(BUDGETS)) {
    const actual = sizes[what as keyof typeof sizes];
    const within = actual <= budget;
    if (!within) exceeded = true;

    const headroom = budget - actual;
    console.log(
      `${within ? "within" : "OVER  "}  ${what.padEnd(11)} ` +
        `${actual.toFixed(1).padStart(6)} KB of ${budget} KB ` +
        `(${headroom >= 0 ? `${headroom.toFixed(1)} KB to spare` : `${(-headroom).toFixed(1)} KB over`})`,
    );
  }

  if (exceeded) {
    console.error(
      "\nThe initial load is over budget.\n\n" +
        "Something new is being downloaded before the application can start.\n" +
        "Usually that is an import at the top of a file that only one page\n" +
        "needs — moving it to a dynamic import inside that page keeps it out\n" +
        "of everybody else's first visit.\n\n" +
        "If the growth is deliberate, raise the budget in this script and say\n" +
        "in the commit what was added and why it belongs in the first load.",
    );
    process.exit(1);
  }

  // The largest few, so somebody watching the number knows where it lives.
  const largest = [...blocking]
    .map((path) => ({ path, size: transferred(path) }))
    .sort((a, b) => b.size - a.size)
    .slice(0, 3);

  console.log(
    `\nLargest blocking: ${largest
      .map((entry) => `${entry.path.split("/").pop()} ${entry.size.toFixed(1)} KB`)
      .join(", ")}`,
  );
}

main();
