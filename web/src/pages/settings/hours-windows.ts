import { duration } from '../../lib/format';
// The lines of the working hours: "these days, these hours". Several are text in schedule.windows
// ("Sun-Thu 18:30-07:30"), read into a Row each and written back in the one exact form. One line alone is
// schedule.days, start and stop_after, called Simple here.
// testdata/schedule-windows.json says how a row may be written; the Go tests read the same file.
import { clockText, dayRange, dayRuns, daysValue, minutesOf, pickedDays, samePicks, shortDay, weekdays, type Weekday } from './schedule-window';

export type Row = { days: Weekday[]; start: string; stop: string };
export const maxRows = 14;

const DAY = 24 * 60, WEEK = 7 * DAY;

/** The rows of a schedule as text; none when Simple counts. */
export function windowsOf(schedule: Record<string, unknown> | undefined): string[] {
  const windows = schedule?.windows;
  return Array.isArray(windows) ? windows.map(String) : [];
}

/** "7:30" as "07:30", '' for what is not a time. */
const clock = (text: unknown) => { const minutes = minutesOf(text); return minutes === null ? '' : clockText(minutes); };

/** The place in the week of "Sun", "thurs" or "Sunday": at least three letters that begin a weekday's name. -1 for anything else. */
function dayAt(text: string): number {
  const name = text.trim().toLowerCase();
  return /^[a-z]{3,}$/.test(name) ? weekdays.findIndex((day) => day.toLowerCase().startsWith(name)) : -1;
}

/** "Sun-Thu", "Mon,Wed", "Fri-Mon" or "every day" as weekdays; none when a part is not a day. */
function daysOf(text: string): Weekday[] {
  if (/^every\s+day$/i.test(text)) return [...weekdays];
  const parts = text.split(',').filter((part) => part.trim()).map((part) => part.split('-').map(dayAt));
  if (parts.some((ends) => ends.length > 2 || ends.includes(-1))) return [];
  // A range runs forward through the week to its end, also over Saturday.
  const picked = parts.flatMap(([from, to = from]) => weekdays.filter((_, day) => (day - from + 7) % 7 <= (to - from + 7) % 7));
  return pickedDays(picked);
}

/** White space of any kind reads as one space, as in Go (hours_rows.go): what unicode.IsSpace says and the
    byte order mark. \s is that without U+0085. */
export function parseWindow(text: string): Row {
  const match = /^(.*?)\s*([0-9:]*)\s*-\s*([0-9:]*)$/.exec(text.replace(/[\s\u0085]+/g, ' ').trim().replaceAll('–', '-'));
  return match ? { days: daysOf(match[1]), start: clock(match[2]), stop: clock(match[3]) } : { days: [], start: '', stop: '' };
}

/** The exact form. A row that is not finished keeps its gap, so that it stays in the draft and Save names it. */
export function formatWindow(row: Row): string {
  const days = row.days.length === 7 ? 'Every day'
    : dayRuns(row.days).map((run) => run.length > 1 ? dayRange(run) : shortDay(run[0])).join(',');
  return `${days} ${row.start}-${row.stop}`;
}

/** The one row that says what Simple says: its days, its start, its stop or the start again. */
export function rowFromSimple(schedule: Record<string, unknown>): Row {
  const start = clock(schedule.start);
  return { days: pickedDays(schedule.days), start, stop: clock(schedule.stop_after) || start };
}

/** The rows in force, as hours.windows of the status says them: the rows, or else the one row that Simple
    says; none without a weekday. */
export function rowsInForce(schedule: Record<string, unknown> | undefined): string[] {
  const windows = windowsOf(schedule), simple = rowFromSimple(schedule ?? {});
  return windows.length || !simple.days.length ? windows : [formatWindow(simple)];
}

/** The keys of Simple that must change so that it says row; none when it says it already. */
export function simpleFromRow(schedule: Record<string, unknown>, row: Row): [key: string, value: unknown][] {
  // An empty stop of Simple is the start again, so it is compared once Simple has the start of the row.
  const simple = rowFromSimple({ ...schedule, start: row.start });
  return [
    ...(samePicks(simple.days, row.days) ? [] : [['schedule.days', daysValue(row.days)] as [string, unknown]]),
    ...(clock(schedule.start) === row.start ? [] : [['schedule.start', row.start] as [string, unknown]]),
    ...(simple.stop === row.stop ? [] : [['schedule.stop_after', row.stop] as [string, unknown]])
  ];
}

/** A new row: the days no row has, the times of the last row. */
export function nextRow(rows: Row[]): Row {
  const last = rows[rows.length - 1];
  return { days: weekdays.filter((day) => !rows.some((row) => row.days.includes(day))), start: last?.start ?? '', stop: last?.stop ?? '' };
}

/** Whether a row has a day, a start and a stop. One that lacks any is kept, and left out of the week. */
export const finished = (row: Row): boolean => row.days.length > 0 && row.start !== '' && row.stop !== '';

type Span = [from: number, to: number];

/** The last stretch runs over the end of the week into the first ones it reaches. */
function joinEnds(list: Span[]): Span[] {
  const first = list[0], last = list[list.length - 1];
  if (list.length < 2 || last[1] - WEEK < first[0]) return list;
  return joinEnds([...list.slice(1, -1), [last[0], Math.max(last[1], first[1] + WEEK)]]);
}

/** When any finished row holds: stretches in minutes of the week from Sunday 00:00, in order and apart.
    The last one may end after the week does, which is in the next week. The whole week is [0, WEEK]. */
function stretches(rows: Row[]): Span[] {
  const spans = rows.filter(finished).flatMap((row) => {
    const from = minutesOf(row.start) ?? 0, to = minutesOf(row.stop) ?? 0;
    return row.days.map((day): Span => [weekdays.indexOf(day) * DAY + from, weekdays.indexOf(day) * DAY + (to > from ? to : to + DAY)]);
  }).sort((left, right) => left[0] - right[0]);
  const joined = joinEnds(spans.reduce<Span[]>((done, [from, to]) => {
    const last = done[done.length - 1];
    return last && from <= last[1] ? [...done.slice(0, -1), [last[0], Math.max(last[1], to)]] : [...done, [from, to]];
  }, []));
  return joined.length === 1 && joined[0][1] - joined[0][0] >= WEEK ? [[0, WEEK]] : joined;
}

/** The open parts of one week as [from, to] in minutes from Sunday 00:00, in order. What runs over the end of
    the week is also its beginning. */
export function weekBars(rows: Row[]): [number, number][] {
  return stretches(rows).flatMap(([from, to]): Span[] => to > WEEK ? [[0, to - WEEK], [from, WEEK]] : [[from, to]])
    .sort((left, right) => left[0] - right[0]);
}

/** How long a row is open: "13 h, to the next day", "23 h", "24 h". '' while a time is missing. */
export function lengthText(row: Row): string {
  const from = minutesOf(row.start), to = minutesOf(row.stop);
  if (from === null || to === null) return '';
  return to > from ? duration((to - from) * 60_000) : to === from ? duration(DAY * 60_000) : `${duration((to - from + DAY) * 60_000)}, to the next day`;
}

/** "Open: Sun 18:30 to Mon 07:30; Thu 18:30 to Fri 23:00." "Open all week." "Never open." */
export function stretchesText(rows: Row[]): string {
  const list = stretches(rows);
  if (!list.length) return 'Never open.';
  if (list[0][1] - list[0][0] === WEEK) return 'Open all week.';
  const dayOf = (minute: number) => Math.floor(minute / DAY);
  const at = (minute: number) => `${shortDay(weekdays[dayOf(minute) % 7])} ${clockText(minute % DAY)}`;
  return `Open: ${list.map(([from, to]) => `${at(from)} to ${dayOf(from) === dayOf(to) ? clockText(to % DAY) : at(to)}`).join('; ')}.`;
}

/** What Save said about a row: "schedule.windows: row 2: pick at least one day" is
    { row: 1, text: 'Pick at least one day.' }; without a row number row is -1; '' is null. */
export function rowProblem(error: string): { row: number; text: string } | null {
  const match = /^(?:schedule\.windows: )?(?:row (\d+): )?(.+)$/s.exec(error);
  if (!match) return null;
  const said = match[2].replace(/"([^"]*)"/g, '“$1”');
  return { row: match[1] ? Number(match[1]) - 1 : -1, text: `${said[0].toUpperCase()}${said.slice(1)}${/[.!?]$/.test(said) ? '' : '.'}` };
}
