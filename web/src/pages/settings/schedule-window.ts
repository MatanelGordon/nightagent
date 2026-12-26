// Pure helpers for the Working hours section: times of day and weekdays.

export const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'] as const;
export type Weekday = (typeof weekdays)[number];

const DAY = 24 * 60;

/** Minutes after midnight for a 24-hour "H:MM" or "HH:MM" text, or null when it is not a time. */
export function minutesOf(text: unknown): number | null {
  const match = /^(\d{1,2}):(\d{2})$/.exec(typeof text === 'string' ? text : '');
  if (!match) return null;
  const hours = Number(match[1]), minutes = Number(match[2]);
  return hours < 24 && minutes < 60 ? hours * 60 + minutes : null;
}

export function clockText(minutes: number): string {
  return `${String(Math.floor(minutes / 60)).padStart(2, '0')}:${String(minutes % 60).padStart(2, '0')}`;
}

export function durationText(minutes: number): string {
  const hours = Math.floor(minutes / 60), rest = minutes % 60;
  return [hours ? `${hours}h` : '', rest || !hours ? `${rest}m` : ''].filter(Boolean).join(' ');
}

/** What somebody typed as "HH:MM": 1830, 18:30, 18.30, 7 and 6:30 pm are times. null for anything else. */
export function timeOf(text: string): string | null {
  const match = /^(\d{1,2})[:.]?(\d{2})?\s*(?:([ap])\.?(?:m\.?)?)?$/i.exec(text.trim());
  if (!match) return null;
  const [hours, minutes, half] = [Number(match[1]), Number(match[2] ?? 0), match[3]?.toLowerCase()];
  if (minutes > 59 || (half ? hours < 1 || hours > 12 : hours > 23)) return null;
  return clockText((half ? hours % 12 + (half === 'p' ? 12 : 0) : hours) * 60 + minutes);
}

/** The picked weekday names in calendar order (Sunday first). Names that are not weekdays are ignored. */
export function pickedDays(value: unknown): Weekday[] {
  const list = Array.isArray(value) ? value : [];
  return weekdays.filter((day) => list.includes(day));
}

/** Entries of the saved list that are not weekday names. They are kept so that nothing is dropped silently. */
export function otherEntries(value: unknown): unknown[] {
  return (Array.isArray(value) ? value : []).filter((item) => !(weekdays as readonly unknown[]).includes(item));
}

/** The value to save: weekday names in calendar order, then anything that was not a weekday. */
export function daysValue(picked: readonly Weekday[], others: readonly unknown[] = []): unknown[] {
  return [...weekdays.filter((day) => picked.includes(day)), ...others];
}

export function samePicks(left: readonly Weekday[], right: readonly Weekday[]): boolean {
  return left.length === right.length && left.every((day) => right.includes(day));
}

export const shortDay = (day: Weekday) => day.slice(0, 3);
/** "Sun-Thu" for a run of days. */
export const dayRange = (run: readonly Weekday[]) => `${shortDay(run[0])}-${shortDay(run[run.length - 1])}`;

/** The picked days as runs of days that follow each other. They begin at the first day, Sunday first, whose
    day before is not picked, so that Fri, Sat, Sun is one run. */
export function dayRuns(picked: readonly Weekday[]): Weekday[][] {
  const begin = Math.max(0, weekdays.findIndex((day, index) => picked.includes(day) && !picked.includes(weekdays[(index + 6) % 7])));
  const ordered = weekdays.map((_, step) => weekdays[(begin + step) % 7]);
  return ordered.reduce<Weekday[][]>((runs, day, at) => {
    if (!picked.includes(day)) return runs;
    return at > 0 && picked.includes(ordered[at - 1]) ? [...runs.slice(0, -1), [...runs[runs.length - 1], day]] : [...runs, [day]];
  }, []);
}

/** "Sun-Thu", "Every day", "Mon, Wed, Fri" or "Never: no working hours". Runs of three or more days read as a range. */
export function daysSummary(picked: readonly Weekday[]): string {
  if (!picked.length) return 'Never: no working hours';
  if (picked.length === 7) return 'Every day';
  return dayRuns(picked).flatMap((run) => run.length > 2 ? [dayRange(run)] : run.map(shortDay)).join(', ');
}
