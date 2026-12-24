import type { TimeValue } from '../engine';
import { dateTimeParts } from '../../lib/format';

export function partsOf(value: TimeValue, zone: string): Record<string, string> {
  return dateTimeParts(value, { timeZone: zone }) ?? {};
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
  return `${Number(part.day)} ${part.monthName} ${part.hour}:${part.minute}${seconds ? `:${part.second}` : ''}`;
}

export function clockTime(value: TimeValue, zone: string, milliseconds = false): string {
  const part = partsOf(value, zone);
  const date = value instanceof Date ? value : new Date(typeof value === 'number' ? value : String(value));
  return `${part.hour}:${part.minute}:${part.second}${milliseconds ? `.${String(date.getMilliseconds()).padStart(3, '0')}` : ''}`;
}

export function availableZones(): string[] {
  const supported = (Intl as typeof Intl & { supportedValuesOf?: (key: 'timeZone') => string[] }).supportedValuesOf?.('timeZone') ?? [];
  return [...new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...supported])].filter(Boolean).sort();
}
