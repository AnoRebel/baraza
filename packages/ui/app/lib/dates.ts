import { TZDate, tz } from "@date-fns/tz";
import {
  addDays,
  format,
  formatDistanceToNowStrict,
  isSameDay,
  isSameYear,
  type Locale,
  parseISO,
} from "date-fns";
import { enUS } from "date-fns/locale/en-US";

import { spoken } from "./spoken";

/**
 * When something happened, said the same way everywhere.
 *
 * Through date-fns rather than the browser's own formatter, for two reasons
 * that only show up in a second client. `toLocaleString` asks the runtime for
 * its idea of a locale, and the desktop webview's is not always the browser's —
 * so the same message could be stamped differently in the two clients. And a
 * format written as an options bag is written out again at every call site,
 * which is how a conversation ends up with two ways of writing a time.
 *
 * The zone is explicit. A server records an instant; where it is read decides
 * what o'clock that was, and leaving it implicit means it silently follows
 * whatever the process happens to think — which on a desktop client launched
 * from a tray can differ from the session that started it.
 */

/** Made when first asked for, and then kept: making one takes a millisecond or two. */
function kept<T>(make: () => T) {
  let made: T | undefined;
  return () => (made ??= make());
}

/** In a browser without Swahili, English rather than whatever its own is. */
const IN_SWAHILI = ["sw", "en"];

/** Months or days by name, from the browser: date-fns has no Swahili. */
const named = (options: Intl.DateTimeFormatOptions) =>
  kept(
    () => new Intl.DateTimeFormat(IN_SWAHILI, { ...options, calendar: "gregory", timeZone: "UTC" }),
  );
const months = named({ month: "long" });
const shortMonths = named({ month: "short" });
const weekdays = named({ weekday: "long" });
const durations = kept(() => new Intl.RelativeTimeFormat(IN_SWAHILI));

/** Sunday first. The browser shortens the days to themselves, or to "S M T". */
const SHORTEST_DAYS = ["Jpi", "Jtt", "Jnn", "Jtn", "Alh", "Iju", "Jmo"];

const swahili: Locale = {
  ...enUS,
  code: "sw",
  localize: {
    ...enUS.localize,
    ordinalNumber: String,
    month: (month, { width } = {}) =>
      (width === "wide" ? months() : shortMonths()).format(Date.UTC(2026, month)),
    // The first of February 2026 was a Sunday.
    day: (day, { width } = {}) =>
      width === "short" ? SHORTEST_DAYS[day]! : weekdays().format(Date.UTC(2026, 1, 1 + day)),
  },
  // Only as howLongAgo asks for it, with a token like "xMinutes". In lower case,
  // since the browser begins seconds, and nothing else, with a capital.
  formatDistance: (token, count, options) =>
    durations()
      .format(
        (options?.comparison ?? 0) > 0 ? count : -count,
        token.slice(1).toLowerCase() as Intl.RelativeTimeFormatUnit,
      )
      .toLowerCase(),
};

/** The language being spoken, for what takes one of date-fns's. */
export const dateLocale = () => (spoken.value === "sw" ? swahili : enUS);

/**
 * A date in a pattern of its own, for reading. Never for the server or a field,
 * which want it the same in every language: that is date-fns's own `format`.
 */
export function formatSpoken(
  value: string | number | Date,
  pattern: string,
  timeZone?: string,
): string {
  return format(instant(value), pattern, { ...zone(timeZone), locale: dateLocale() });
}

/** The zone times are shown in: this machine's, unless one is given. */
function zone(timeZone?: string) {
  return timeZone ? { in: tz(timeZone) } : undefined;
}

/** An instant from the API, which sends ISO 8601. */
function instant(value: string | number | Date): Date {
  if (value instanceof Date) return value;
  if (typeof value === "number") return new Date(value);
  return parseISO(value);
}

/** "14:32" — the time alone, for a message in a conversation. */
export function atTime(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "HH:mm", timeZone);
}

/** "Monday, 7 September" — the separator between days in a conversation. */
export function onDay(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "EEEE, d MMMM", timeZone);
}

/** "7 Sep 14:32" — a day and time together, where both matter. */
export function onDayAtTime(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "d MMM HH:mm", timeZone);
}

/** "7 Sep 2026" — a date where the year is worth stating. */
export function onDate(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "d MMM yyyy", timeZone);
}

/** "7 Sep 2026, 14:32" — everything, for a record somebody may quote. */
export function fully(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "d MMM yyyy, HH:mm", timeZone);
}

/** "December 2026" — the heading over a month of something. */
export function inMonth(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "MMMM yyyy", timeZone);
}

/** "7 Dec" — a day, under a heading that already gives the year. */
export function dayOfMonth(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "d MMM", timeZone);
}

/** "31 December", or "4 January 2027" in another year — a day, in a sentence. */
export function dayAndMonth(value: string | number | Date, timeZone?: string): string {
  const thisYear = isSameYear(instant(value), Date.now(), zone(timeZone));
  return formatSpoken(value, thisYear ? "d MMMM" : "d MMMM yyyy", timeZone);
}

/** "Tue 14:32" — a weekday and a time, for something being scheduled. */
export function onWeekdayAtTime(value: string | number | Date, timeZone?: string): string {
  return formatSpoken(value, "EEE HH:mm", timeZone);
}

/**
 * "3 minutes ago", or "in 3 minutes" for what is to come. The whole of it, since
 * in Swahili the word for "ago" goes by what is counted.
 *
 * Strict, so a minute and a half is "2 minutes" rather than "about 2 minutes":
 * a conversation wants the number, and the hedging reads as uncertainty about
 * something the client knows exactly.
 */
export function howLongAgo(value: string | number | Date): string {
  return formatDistanceToNowStrict(instant(value), { addSuffix: true, locale: dateLocale() });
}

/**
 * A calendar day the server sent as a day — "2026-10-18" — read as that day.
 *
 * Not an instant, and never put through one: `new Date("2026-10-18")` is
 * midnight UTC, which is the 17th for everybody west of Greenwich. The day's
 * own numbers are formatted as they are, so it reads the same in Honolulu as
 * in Tokyo — the date a project chose is the date everybody sees.
 */
function calendarDay(day: string): Date {
  const [year, month, date] = day.split("-").map(Number);
  // The process's own calendar, used only to carry the three numbers to the
  // formatter, which reads them back in the same calendar.
  return new Date(year ?? 1970, (month ?? 1) - 1, date ?? 1);
}

/** "18 Oct 2026" — a day a project planned by, exactly as it was chosen. */
export function onCalendarDay(day: string): string {
  return formatSpoken(calendarDay(day), "d MMM yyyy");
}

/** "Sun 18 Oct" — a planned day, with its weekday, where the year goes without saying. */
export function onCalendarWeekday(day: string): string {
  return formatSpoken(calendarDay(day), "EEE d MMM");
}

/** Today in a zone, as a day: "2026-10-18". What a project's calendar says now. */
export function todayIn(timeZone: string): string {
  return format(new Date(), "yyyy-MM-dd", { in: tz(timeZone) });
}

/** The day so many days after another, both as "YYYY-MM-DD". */
export function daysAfter(day: string, days: number): string {
  const moved = calendarDay(day);
  moved.setDate(moved.getDate() + days);
  return format(moved, "yyyy-MM-dd");
}

/**
 * The shortest thing that still says when.
 *
 * Today gives the time, this year the day and month, and anything older the
 * year as well — so a timestamp carries only what the reader cannot infer.
 */
export function whenBriefly(value: string | number | Date, timeZone?: string): string {
  const at = instant(value);
  const now = new Date();

  /*
   * "Today" in the zone being shown, not the zone the process happens to run
   * in. They differ whenever a zone is given — two in the morning in Dar es
   * Salaam is still yesterday in UTC — and comparing in one zone while
   * formatting in the other printed a bare time for something from yesterday.
   */
  const where = zone(timeZone);
  if (isSameDay(at, now, where)) return atTime(at, timeZone);
  if (isSameYear(at, now, where)) return onDayAtTime(at, timeZone);
  return fully(at, timeZone);
}

/**
 * The instant a number of days from now, as RFC 3339 in UTC.
 *
 * For a server that wants an absolute instant — an availability that lapses,
 * say — rather than a wall-clock date that means something different in each
 * time zone it is read in.
 */
export function daysFromNow(days: number): string {
  return addDays(new Date(), days).toISOString();
}

/**
 * The instant a wall-clock time names in a zone, as RFC 3339 — "2026-11-03T09:00"
 * in Dar es Salaam is 06:00 UTC, whatever zone this machine runs in.
 *
 * For a datetime-local field, whose value has no zone of its own: the zone is
 * the one the person chose, not the process's. Undefined for an empty or
 * unreadable value.
 */
export function wallClockIn(value: string, timeZone: string): string | undefined {
  const parts = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value);
  if (!parts) return undefined;
  const [, year, month, day, hour, minute] = parts.map(Number) as number[];
  const at = new TZDate(year!, month! - 1, day!, hour!, minute!, timeZone);
  return Number.isNaN(at.getTime()) ? undefined : new Date(at.getTime()).toISOString();
}

/** An instant as a datetime-local field's value, in a zone: wallClockIn backwards. */
export function wallClockOf(value: string, timeZone: string): string {
  return format(new TZDate(instant(value).getTime(), timeZone), "yyyy-MM-dd'T'HH:mm");
}
