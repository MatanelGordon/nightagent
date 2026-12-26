// Pure helpers for the Working hours section: the stop time with its "+1", and the weekday picker.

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

export type StopWindow = {
  /** The time is on the day after the start: it is earlier than the start. */
  nextDay: boolean;
  /** The time and the start are the same minute. Working hours then last 24 hours. */
  same: boolean;
  /** Minutes from the start to the time, 0 when they are the same minute. */
  minutes: number;
  /** The time as HH:MM. */
  stop: string;
  /** "Stops the next day at 07:30 · Working hours last 14h 30m". */
  text: string;
};

export type WindowOptions = {
  /** What the time does: "Stops" for Stop after, "Gives up" for the cutoff. */
  verb?: string;
  /** Whether the length of the working hours follows, as for Stop after. */
  length?: boolean;
};

/** What a time means next to the Start time, or null while either is not a valid time. */
export function stopWindow(start: unknown, stop: unknown, options: WindowOptions = {}): StopWindow | null {
  const { verb = 'Stops', length = true } = options;
  const from = minutesOf(start), to = minutesOf(stop);
  if (from === null || to === null) return null;
  const nextDay = to < from, same = to === from;
  const minutes = same ? 0 : (to - from + DAY) % DAY;
  const at = clockText(to);
  const text = same
    ? 'Same minute as Start' + (length ? ', so working hours last 24 hours' : '')
    : `${verb} the ${nextDay ? 'next' : 'same'} day at ${at}${length ? ` · Working hours last ${durationText(minutes)}` : ''}`;
  return { nextDay, same, minutes, stop: at, text };
}

/** The text a time input takes: "7:30" becomes "07:30", anything else that is not a time stays as it is. */
export function timeInputValue(value: unknown): string {
  const minutes = minutesOf(value);
  return minutes === null ? String(value ?? '') : clockText(minutes);
}

/** What a time input gave: "HH:MM", also when a browser adds seconds. */
export function timeFromInput(text: string): string {
  return /^\d\d:\d\d:\d\d(\.\d+)?$/.test(text) ? text.slice(0, 5) : text;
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

export const dayPresets: { id: string; label: string; days: Weekday[] }[] = [
  { id: 'every', label: 'Every day', days: [...weekdays] },
  { id: 'sun-thu', label: 'Sun-Thu', days: weekdays.slice(0, 5) },
  { id: 'weekdays', label: 'Weekdays', days: weekdays.slice(1, 6) },
  { id: 'weekend', label: 'Weekend', days: ['Sunday', 'Saturday'] }
];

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
