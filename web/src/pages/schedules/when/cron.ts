// Reads a cron expression the way the server does (recurring_time.go) and says it in words.
export type CronSets = { minutes: number[]; hours: number[]; days: number[]; months: number[]; weekdays: number[] };

type Field = { min: number; max: number; names: string[] };

const MONTH_CODES = ['JAN', 'FEB', 'MAR', 'APR', 'MAY', 'JUN', 'JUL', 'AUG', 'SEP', 'OCT', 'NOV', 'DEC'];
const DAY_CODES = ['SUN', 'MON', 'TUE', 'WED', 'THU', 'FRI', 'SAT'];
const FIELDS: Field[] = [
  { min: 0, max: 59, names: [] }, { min: 0, max: 23, names: [] }, { min: 1, max: 31, names: [] },
  { min: 1, max: 12, names: MONTH_CODES }, { min: 0, max: 7, names: DAY_CODES }
];
const MONTH_NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const DAY_NAMES = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MAX_CRON_LENGTH = 256;

function cut(text: string, separator: string): [string, string, boolean] {
  const at = text.indexOf(separator);
  return at < 0 ? [text, '', false] : [text.slice(0, at), text.slice(at + 1), true];
}

function digits(text: string): number | null {
  return /^[0-9]+$/.test(text) && Number(text) <= 255 ? Number(text) : null;
}

function value(field: Field, text: string): number | null {
  const named = field.names.indexOf(text.toUpperCase());
  if (named >= 0) return field.min + named;
  const n = digits(text);
  return n !== null && n >= field.min && n <= field.max ? n : null;
}

function parsePart(field: Field, part: string): number[] | null {
  const [body, stepText, hasStep] = cut(part, '/');
  const [first, last, isRange] = cut(body, '-');
  let from = field.min, to = field.max;
  if (body !== '*') {
    const start = value(field, first);
    const end = isRange ? value(field, last) : start;
    if (start === null || end === null || end < start) return null;
    from = start;
    to = end;
  }
  let step = 1;
  if (hasStep) {
    const n = digits(stepText);
    if (n === null || n === 0 || (body !== '*' && !isRange)) return null;
    step = n;
  }
  const values: number[] = [];
  for (let n = from; n <= to; n += step) values.push(n);
  return values;
}

function parseField(field: Field, text: string): number[] | null {
  const found = new Set<number>();
  for (const part of text.split(',')) {
    const values = parsePart(field, part);
    if (!values) return null;
    values.forEach((n) => found.add(n));
  }
  return [...found].sort((a, b) => a - b);
}

// Returns the sets of values that the server would use, or null when it refuses the text.
export function parseCron(expression: string): CronSets | null {
  if (typeof expression !== 'string' || expression.length > MAX_CRON_LENGTH || expression.startsWith('@')) return null;
  const words = expression.split(/[ \t]+/).filter((word) => word !== '');
  if (words.length !== FIELDS.length) return null;
  const sets: number[][] = [];
  for (let i = 0; i < FIELDS.length; i++) {
    const values = parseField(FIELDS[i], words[i]);
    if (!values) return null;
    sets.push(values);
  }
  const weekdays = [...new Set(sets[4].map((n) => n % 7))].sort((a, b) => a - b);
  return { minutes: sets[0], hours: sets[1], days: sets[2], months: sets[3], weekdays };
}

const pad = (n: number) => String(n).padStart(2, '0');
export const clock = (hour: number, minute: number) => `${pad(hour)}:${pad(minute)}`;

export function joinList(items: string[]): string {
  return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

function ordinal(n: number): string {
  const ending = n % 100 >= 11 && n % 100 <= 13 ? 'th' : ({ 1: 'st', 2: 'nd', 3: 'rd' } as Record<number, string>)[n % 10] ?? 'th';
  return `${n}${ending}`;
}

function step(values: number[]): number | null {
  if (values.length < 3) return null;
  const gap = values[1] - values[0];
  return values.every((n, i) => i === 0 || n - values[i - 1] === gap) ? gap : null;
}

function isRun(values: number[]): boolean {
  return values.every((n, i) => i === 0 || n - values[i - 1] === 1);
}

// A set that is one unbroken run of three or more values, also over the end of the cycle.
function circularRun(values: number[], min: number, size: number): [number, number] | null {
  const has = new Set(values);
  const wrap = (n: number) => ((n - min + size) % size) + min;
  const starts = values.filter((n) => !has.has(wrap(n - 1)));
  if (values.length < 3 || values.length >= size || starts.length !== 1) return null;
  return [starts[0], wrap(starts[0] + values.length - 1)];
}

type Days = { text: string; shape: 'one' | 'run' | 'list' };

function weekdayPhrase(weekdays: number[]): Days {
  const run = circularRun(weekdays, 0, 7);
  if (run) return { text: `${DAY_NAMES[run[0]]} to ${DAY_NAMES[run[1]]}`, shape: 'run' };
  return { text: joinList(weekdays.map((n) => DAY_NAMES[n])), shape: weekdays.length === 1 ? 'one' : 'list' };
}

// The weekdays as a weekly schedule or a cron expression says them. Sunday is 0.
export function weekdaysWords(weekdays: number[]): string {
  const sorted = [...new Set(weekdays)].sort((a, b) => a - b);
  if (sorted.length === 7) return 'Every day';
  const phrase = weekdayPhrase(sorted);
  return phrase.shape === 'one' ? `Every ${phrase.text}` : phrase.text;
}

function monthPhrase(months: number[]): { text: string; run: boolean } {
  const run = circularRun(months, 1, 12);
  if (run) return { text: `${MONTH_NAMES[run[0] - 1]} to ${MONTH_NAMES[run[1] - 1]}`, run: true };
  return { text: joinList(months.map((n) => MONTH_NAMES[n - 1])), run: false };
}

function dayOfMonthPhrase(days: number[]): string {
  const items: string[] = [];
  for (let i = 0; i < days.length;) {
    let end = i;
    while (end + 1 < days.length && days[end + 1] === days[end] + 1) end++;
    if (end - i >= 2) items.push(`${ordinal(days[i])} to the ${ordinal(days[end])}`);
    else for (let n = i; n <= end; n++) items.push(ordinal(days[n]));
    i = end + 1;
  }
  return `On the ${joinList(items)}`;
}

const hoursEnding = (hours: number[]) =>
  hours.length === 24 ? 'of every hour'
    : isRun(hours) ? `of every hour from ${hours[0]} to ${hours[hours.length - 1]}`
      : `of the hours ${joinList(hours.map(String))}`;

const clockList = (minutes: number[], hours: number[]) => `at ${joinList(hours.flatMap((h) => minutes.map((m) => clock(h, m))))}`;

function hourlyWords(minute: number, hours: number[]): string | null {
  const gap = step(hours);
  if (gap === null) return null;
  if (hours.length === 24) return minute === 0 ? 'every hour' : `every hour at minute ${minute}`;
  const every = gap === 1 ? 'every hour' : `every ${gap} hours`;
  return `${every} from ${clock(hours[0], minute)} to ${clock(hours[hours.length - 1], minute)}`;
}

function steppedWords(minutes: number[], gap: number, hours: number[]): string {
  const every = gap === 1 ? 'every minute' : `every ${gap} minutes`;
  const last = minutes[minutes.length - 1];
  const wholeHour = minutes[0] === 0 && 60 % gap === 0 && last === 60 - gap;
  if (wholeHour && hours.length === 24) return every;
  if (wholeHour && isRun(hours)) return `${every} from ${clock(hours[0], 0)} to ${clock(hours[hours.length - 1], last)}`;
  if (wholeHour) return `${every} in the hours ${joinList(hours.map(String))}`;
  if (hours.length === 1) return `${every} from ${clock(hours[0], minutes[0])} to ${clock(hours[0], last)}`;
  return `${every} from minute ${minutes[0]} to ${last} ${hoursEnding(hours)}`;
}

// The times of the day: "at 09:00 and 17:00" or "every 15 minutes from 09:00 to 17:45".
function timesWords(minutes: number[], hours: number[]): string {
  if (minutes.length * hours.length <= 4) return clockList(minutes, hours);
  if (minutes.length === 1) return hourlyWords(minutes[0], hours) ?? clockList(minutes, hours);
  const gap = step(minutes);
  if (gap !== null) return steppedWords(minutes, gap, hours);
  if (hours.length === 1) return clockList(minutes, hours);
  return `at minutes ${joinList(minutes.map(String))} ${hoursEnding(hours)}`;
}

function daysWords(sets: CronSets): string {
  const everyDay = sets.days.length === 31, anyWeekday = sets.weekdays.length === 7;
  const months = sets.months.length === 12 ? null : monthPhrase(sets.months);
  const inMonths = months ? (months.run ? ` from ${months.text}` : ` in ${months.text}`) : '';
  const weekdays = weekdayPhrase(sets.weekdays);
  if (everyDay && anyWeekday) return `Every day${inMonths}`;
  if (everyDay) return `${weekdaysWords(sets.weekdays)}${inMonths}`;
  const monthEnding = !months ? ' of the month' : months.run ? ` of each month from ${months.text}` : ` of ${months.text}`;
  const ofMonth = dayOfMonthPhrase(sets.days) + monthEnding;
  if (anyWeekday) return ofMonth;
  const also = weekdays.shape === 'run' ? weekdays.text : `every ${weekdays.text}`;
  return `${ofMonth}, and also ${also}${inMonths}`;
}

// Returns the rule in words, or '' when the text cannot be read as five fields. A rule that never matches a date
// still gets its words: the server says what is wrong with it.
export function cronWords(expression: string): string {
  const sets = parseCron(expression);
  if (!sets) return '';
  const times = timesWords(sets.minutes, sets.hours);
  const unrestricted = sets.days.length === 31 && sets.weekdays.length === 7 && sets.months.length === 12;
  // "Every day at minute 5 of every hour" says the same thing twice.
  if (unrestricted && /^(every|at minutes) /.test(times)) return times[0].toUpperCase() + times.slice(1);
  const days = daysWords(sets);
  const both = sets.days.length < 31 && sets.weekdays.length < 7;
  return `${days}${times.startsWith('every') || both ? ', ' : ' '}${times}`;
}
