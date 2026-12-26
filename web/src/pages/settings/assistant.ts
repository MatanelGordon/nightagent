import { rowsText } from '../../lib/runs/hours';
import { windowsOf } from './hours-windows';
import { clockText, daysSummary, minutesOf, pickedDays, stopWindow } from './schedule-window';

export type AssistInfo = {
  ready: boolean;
  code?: string;
  reason?: string;
  model?: string;
  host?: string;
  default_prompt: string;
  request_chars: number;
  prompt_chars: number;
  reply: number;
  timeout?: string;
};
export type AssistChange = { key: string; value: unknown; reason: string };
export type AssistRejected = { key: string; kind: string; reason: string };
export type AssistResult = { changes: AssistChange[]; rejected: AssistRejected[]; note: string; model?: string };

const timeKeys = new Set(['schedule.stop_after', 'budget.cutoff']);

/** A value as the owner reads it: "Mon-Fri", "06:00 (+1)", "Sun–Thu 18:30–07:30", "none", "on". `start` is the Start time that goes with it. */
export function showValue(key: string, value: unknown, start?: unknown): string {
  if (key === 'schedule.windows') return rowsText(windowsOf({ windows: value })) || 'none';
  if (key === 'schedule.days' && Array.isArray(value)) return daysSummary(pickedDays(value));
  if (timeKeys.has(key) || key === 'schedule.start') {
    if (value === '') return 'none';
    if (typeof value === 'string' && minutesOf(value) !== null) {
      const next = timeKeys.has(key) && stopWindow(start, value)?.nextDay;
      return `${clockText(minutesOf(value) as number)}${next ? ' (+1)' : ''}`;
    }
  }
  if (typeof value === 'boolean') return value ? 'on' : 'off';
  if (Array.isArray(value)) return value.length ? value.join(', ') : 'none';
  if (value === '' || value === undefined || value === null) return 'empty';
  return String(value);
}

/** What the days of a proposal say in full, for a tooltip. */
export function fullValue(value: unknown): string {
  return Array.isArray(value) ? value.join(', ') : String(value ?? '');
}
