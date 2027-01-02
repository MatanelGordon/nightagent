import type { Rule, ScheduleIssue } from '../api';
import { clock, cronWords, joinList, weekdaysWords } from './cron';

export type WhenInput = { type: string; summary?: string; timezone: string; schedule?: Rule | null; issue?: ScheduleIssue | null };
export type WhenView = {
  kind: 'daily' | 'weekly' | 'cron' | 'interval' | 'script' | 'unknown';
  sentence: string;
  days?: boolean[];
  time?: string;
  code?: string;
  strip?: number[];
  dense?: boolean;
  offset?: string;
  error?: string;
};
type Options = { serviceZone?: string; at?: string | number | Date };

const DAY_NAMES = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MONTH_NAMES = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const EVERY = /^([1-9]\d{0,9})([smhdw])$/;
const INSTANT = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,3})?(Z|[+-]\d{2}:\d{2})$/;
const UNITS: Record<string, { seconds: number; name: string }> = {
  s: { seconds: 1, name: 'second' }, m: { seconds: 60, name: 'minute' }, h: { seconds: 3600, name: 'hour' },
  d: { seconds: 86400, name: 'day' }, w: { seconds: 604800, name: 'week' }
};
const DAY_SECONDS = 86400;
const DENSE_BELOW_SECONDS = 30 * 60;

const text = (value: unknown): string | undefined => (typeof value === 'string' ? value : undefined);
const pad = (n: number) => String(n).padStart(2, '0');

const formatters = new Map<string, Intl.DateTimeFormat | null>();

function formatterFor(zone: string): Intl.DateTimeFormat | null {
  if (!formatters.has(zone)) {
    try {
      formatters.set(zone, new Intl.DateTimeFormat('en-US', {
        timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric'
      }));
    } catch {
      formatters.set(zone, null);
    }
  }
  return formatters.get(zone) ?? null;
}

type Wall = { year: number; month: number; day: number; hour: number; minute: number; offsetMs: number };

// The clock on the wall of a zone at one moment, and how far the zone is from UTC then.
function wallClock(zone: string | undefined, ms: number): Wall | null {
  const formatter = zone ? formatterFor(zone) : null;
  if (!formatter || !Number.isFinite(ms)) return null;
  const found: Record<string, number> = {};
  for (const part of formatter.formatToParts(new Date(ms))) if (part.type !== 'literal') found[part.type] = Number(part.value);
  const { year, month, day, hour, minute, second } = found;
  const offsetMs = Date.UTC(year, month - 1, day, hour, minute, second) - Math.floor(ms / 1000) * 1000;
  return Number.isFinite(offsetMs) ? { year, month, day, hour, minute, offsetMs } : null;
}

function offsetLabel(offsetMs: number): string {
  const minutes = Math.round(offsetMs / 60000);
  const rest = Math.abs(minutes) % 60;
  return `GMT${minutes < 0 ? '-' : '+'}${Math.floor(Math.abs(minutes) / 60)}${rest ? ':' + pad(rest) : ''}`;
}

function offsetOf(zone: string | undefined, serviceZone: string | undefined, at: number): string | undefined {
  if (!zone || !serviceZone || zone === serviceZone) return undefined;
  const wall = wallClock(zone, at);
  return wall && formatterFor(serviceZone) ? offsetLabel(wall.offsetMs) : undefined;
}

function momentOf(at: Options['at']): number {
  const ms = at === undefined ? Date.now() : new Date(at).getTime();
  return Number.isFinite(ms) ? ms : Date.now();
}

function weekdayIndexes(days: unknown): number[] {
  const names = Array.isArray(days) ? days : [];
  return [...new Set(names.map((name) => DAY_NAMES.indexOf(name)).filter((n) => n >= 0))];
}

function clockView(rule: Rule, summary: string): WhenView {
  const time = text(rule.at);
  const at = time ? ` at ${time}` : '';
  if (rule.type === 'daily') return { kind: 'daily', sentence: `Every day${at}`, days: DAY_NAMES.map(() => true), time };
  const indexes = weekdayIndexes(rule.days);
  const days = DAY_NAMES.map((_, i) => indexes.includes(i));
  return { kind: 'weekly', sentence: indexes.length ? weekdaysWords(indexes) + at : summary, days, time };
}

function everyWords(count: number, unit: string): string {
  return count === 1 ? `Every ${unit}` : `Every ${count} ${unit}s`;
}

function stripOf(anchorMs: number, seconds: number, offsetMs: number): number[] {
  const start = (((Math.floor(anchorMs / 1000) + offsetMs / 1000) % DAY_SECONDS) + DAY_SECONDS) % DAY_SECONDS;
  const minutes = new Set<number>();
  for (let t = start % seconds; t < DAY_SECONDS; t += seconds) minutes.add(Math.floor(t / 60));
  return [...minutes].sort((a, b) => a - b);
}

// The times of an interval that are the same every day: all of them when they are few, or the first one.
// now: 'now ' in a zone whose clock changes, when the change moves these times.
function stripWords(strip: number[], now: string): string {
  const times = strip.map((minute) => clock(Math.floor(minute / 60), minute % 60));
  return times.length <= 4 ? `, ${now}at ${joinList(times)}` : `, ${now}first at ${times[0]} each day`;
}

// Whether a clock change of the coming year moves the times. An hour more or less does not move those of every hour.
// Three dates, because summer time is longer than half a year: one of them has the other offset.
function timesMove(zone: string | undefined, at: number, offsetMs: number, seconds: number): boolean {
  return [91, 182, 273].some((days) => {
    const later = wallClock(zone, at + days * DAY_SECONDS * 1000);
    return !!later && ((later.offsetMs - offsetMs) / 1000) % seconds !== 0;
  });
}

function countedFrom(zone: string, anchorMs: number): string {
  const wall = wallClock(zone, anchorMs);
  return wall ? `, counted from ${wall.day} ${MONTH_NAMES[wall.month - 1]} ${wall.year} ${pad(wall.hour)}:${pad(wall.minute)}` : '';
}

function intervalView(rule: Rule, zone: string | undefined, at: number, summary: string): WhenView {
  const match = EVERY.exec(text(rule.every) ?? '');
  const anchor = text(rule.anchor);
  const anchorMs = anchor && INSTANT.test(anchor) ? Date.parse(anchor) : NaN;
  if (!match || !Number.isFinite(anchorMs)) return { kind: 'interval', sentence: summary };
  const unit = UNITS[match[2]];
  const seconds = Number(match[1]) * unit.seconds;
  const words = everyWords(Number(match[1]), unit.name);
  const repeatsDaily = DAY_SECONDS % seconds === 0;
  const view: WhenView = { kind: 'interval', sentence: repeatsDaily ? words : words + (zone ? countedFrom(zone, anchorMs) : '') };
  if (seconds < DENSE_BELOW_SECONDS) return { ...view, dense: true };
  const wall = wallClock(zone, at);
  if (!repeatsDaily || !wall) return view;
  const strip = stripOf(anchorMs, seconds, wall.offsetMs);
  // An interval of a day is no daily rule: after a clock change it runs at another time.
  const length = seconds === DAY_SECONDS ? 'Every 24 hours' : words;
  return { ...view, sentence: length + stripWords(strip, timesMove(zone, at, wall.offsetMs, seconds) ? 'now ' : ''), strip };
}

function ruleView(rule: Rule, zone: string | undefined, at: number, summary: string): WhenView {
  switch (rule.type) {
    case 'daily': case 'weekly': return clockView(rule, summary);
    case 'cron': {
      const code = text(rule.expression) ?? '';
      return { kind: 'cron', sentence: cronWords(code), code };
    }
    case 'interval': return intervalView(rule, zone, at, summary);
    case 'script': return { kind: 'script', sentence: 'When its script says' };
  }
  return { kind: 'unknown', sentence: summary };
}

// Describes a rule in words and marks. It never throws, whatever the rule holds.
export function describeWhen(item: WhenInput, options: Options = {}): WhenView {
  const summary = text(item?.summary) ?? '';
  try {
    const at = momentOf(options?.at);
    const zone = text(item.timezone);
    const rule = item.schedule && typeof item.schedule === 'object' ? item.schedule : null;
    const view: WhenView = rule ? ruleView(rule, zone, at, summary) : { kind: 'unknown', sentence: summary };
    const offset = offsetOf(zone, text(options?.serviceZone), at);
    const error = text(item.issue?.error);
    return { ...view, ...(offset ? { offset } : {}), ...(error ? { error } : {}) };
  } catch {
    return { kind: 'unknown', sentence: summary };
  }
}
