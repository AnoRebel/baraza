/*
 * What a version brought, as written by hand for each release in
 * whats-new.json and read by both clients: the web from the baraza, the desktop
 * from the signed copy its updater opens.
 */

export const GROUPS = ["new", "better", "fixed"] as const;
export type Group = (typeof GROUPS)[number];

/** Short lines by group. The desktop sends null for a group with nothing in it. */
export type Lines = Partial<Record<Group, string[] | null>>;

export interface VersionNews {
  version: string;
  date: string;
  en: Lines;
  sw: Lines;
}

/**
 * Below zero when the first is older, above when it is newer. By number, since
 * as text 0.10.0 comes before 0.9.0. What follows a dash, as in 0.3.0-beta.1,
 * is left out: words are written for the version it leads up to.
 */
export function compareVersions(a: string, b: string): number {
  const numbers = (version: string) => version.split("-")[0]!.split(".").map(Number);
  const [left, right] = [numbers(a), numbers(b)];
  return left[0]! - right[0]! || left[1]! - right[1]! || left[2]! - right[2]!;
}

/**
 * The versions there are, up to this one. The words are written before a
 * release, and a build made in between must not tell of it.
 */
export const upTo = <V extends { version: string }>(all: V[], version: string): V[] =>
  all.filter((each) => compareVersions(each.version, version) <= 0);

/** As people say it: 0.3.0 is "0.3", and 0.3.1 is itself. */
export const spokenVersion = (version: string) => version.replace(/^(\d+\.\d+)\.0$/, "$1");

/** The groups that have something in them, with English where a line has no Swahili. */
export function groupsOf(news: VersionNews, language: string): { name: Group; lines: string[] }[] {
  return GROUPS.map((name) => {
    const english = news.en[name] ?? [];
    const own = (language === "sw" && news.sw[name]) || english;
    const longer = own.length > english.length ? own : english;
    return { name, lines: longer.map((_, at) => own[at] || english[at]!).filter(Boolean) };
  }).filter(({ lines }) => lines.length);
}
