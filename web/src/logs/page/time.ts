import type { TimeValue } from '../engine';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const clocks = new Map<string, Intl.DateTimeFormat>();

export function partsOf(value: TimeValue, zone: string): Record<string, string> {
  const milliseconds = value instanceof Date ? value.valueOf() : typeof value === 'number' ? value : Date.parse(String(value));
  if (!clocks.has(zone)) clocks.set(zone, new Intl.DateTimeFormat('en-US', {
    timeZone: zone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'
  }));
  return Object.fromEntries(clocks.get(zone)!.formatToParts(new Date(milliseconds)).map(({ type, value: part }) => [type, part]));
}

export function wallOf(value: TimeValue, zone: string): string {
  if (value === null || value === undefined || value === '') return '';
  const part = partsOf(value, zone);
  return `${part.year}-${part.month}-${part.day}T${part.hour}:${part.minute}`;
}

export function timeOfWall(text: string, zone: string): number {
  const match = /^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?$/.exec(text);
  if (!match) return Number.NaN;
  const utc = Date.UTC(+match[1], +match[2] - 1, +match[3], +match[4], +match[5], +(match[6] || 0));
  const offset = (at: number) => {
    const part = partsOf(at, zone);
    return Date.UTC(+part.year, +part.month - 1, +part.day, +part.hour, +part.minute, +part.second) - Math.floor(at / 1000) * 1000;
  };
  return utc - offset(utc - offset(utc));
}

export function shortTime(value: TimeValue, zone: string, seconds = false): string {
  const part = partsOf(value, zone);
  return `${Number(part.day)} ${MONTHS[Number(part.month) - 1]} ${part.hour}:${part.minute}${seconds ? `:${part.second}` : ''}`;
}

export function clockTime(value: TimeValue, zone: string, milliseconds = false): string {
  const part = partsOf(value, zone);
  const date = new Date(typeof value === 'number' ? value : String(value));
  return `${part.hour}:${part.minute}:${part.second}${milliseconds ? `.${String(date.getMilliseconds()).padStart(3, '0')}` : ''}`;
}

export function availableZones(): string[] {
  const supported = (Intl as typeof Intl & { supportedValuesOf?: (key: 'timeZone') => string[] }).supportedValuesOf?.('timeZone') ?? [];
  return [...new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...supported])].filter(Boolean).sort();
}
