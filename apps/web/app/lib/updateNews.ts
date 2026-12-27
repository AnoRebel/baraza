import * as v from "valibot";

import { compareVersions, groupsOf, type VersionNews } from "#layers/ui/app/lib/whats-new";

// Fetched together with the words, and only once there is a version to show, so
// that neither is part of what everybody downloads on every visit.
export { default as UpdateNews } from "#layers/ui/app/components/UpdateNews.vue";

const group = v.nullish(v.array(v.string()));
const lines = v.object({ new: group, better: group, fixed: group });
const words = v.array(
  v.object({
    version: v.pipe(v.string(), v.regex(/^\d+\.\d+\.\d+$/)),
    date: v.string(),
    en: lines,
    sw: lines,
  }),
);

/**
 * What is new in each version since this one, from the new version's own file.
 *
 * Past the browser's kept copy; the service worker keeps none. Throws when
 * there is no such file, which on a server that answers every unknown address
 * with the application's page looks like an answer that is not JSON.
 */
export async function newsSince(running: string): Promise<VersionNews[]> {
  const answer = await fetch("/whats-new.json", {
    cache: "no-store",
    signal: AbortSignal.timeout(5_000),
  });
  return v
    .parse(words, await answer.json())
    .filter((each) => compareVersions(each.version, running) > 0 && groupsOf(each, "en").length);
}
