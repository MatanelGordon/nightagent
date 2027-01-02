import type { CountsResult, LogFilter } from '../engine';

export type Choice = { value: string; label: string; count?: number };

export const LEVELS = ['error', 'warn', 'info', 'debug'];
const PROBLEMS = ['error', 'warn'];
const DOTS: Record<string, string> = { error: 'bg-bad', warn: 'bg-warn', info: 'bg-faint', debug: 'bg-faint' };
const UNITS: [number, string][] = [[1e9, 'B'], [1e6, 'M'], [1e3, 'k']];

export const number = (value = 0) => value.toLocaleString('en-US');

// At most four characters, so a count keeps its room from 0 to 999M: 187, 1.2k, 12k, 123k, 1.2M. Cut, never rounded up.
export function compact(value = 0): string {
  if (value < 1000) return String(value);
  const [size, unit] = UNITS.find(([limit]) => value >= limit)!;
  const tenths = Math.floor(value / (size / 10));
  return `${tenths < 100 ? tenths / 10 : Math.floor(tenths / 10)}${unit}`;
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((item) => b.includes(item));

// The level buttons. Problems is error and warn together: while it is on, it alone is pressed, and error or warn narrows to that one level.
export function levelButtons(counts: CountsResult, chosen: string[] = []) {
  const problems = same(chosen, PROBLEMS);
  return [
    { label: 'All', dots: [], count: counts.total, pressed: !chosen.length, levels: [] },
    { label: 'Problems', dots: PROBLEMS.map((level) => DOTS[level]), count: PROBLEMS.reduce((sum, level) => sum + (counts.levels[level] || 0), 0), pressed: problems, levels: problems ? [] : PROBLEMS },
    ...LEVELS.map((level) => ({
      label: level, dots: [DOTS[level]], count: counts.levels[level] || 0, pressed: !problems && chosen.includes(level),
      levels: problems ? [level] : chosen.includes(level) ? chosen.filter((item) => item !== level) : [...chosen, level]
    }))
  ];
}

const stepName = (key: string) => key.split('/').at(-1)!.replace(/\.md$/, '');
// The chosen value comes first and is always there, also before its count arrives.
const choices = (chosen: string, counted: Record<string, number>, label: (key: string) => string = (key) => key): Choice[] =>
  [...new Set([chosen, ...Object.keys(counted)])].filter(Boolean).map((value) => ({ value, label: label(value), count: counted[value] }));

export const stepKey = (filter: LogFilter) => filter.run && filter.step ? `${filter.run}/${filter.step}` : '';
export const runChoices = (counts: CountsResult, filter: LogFilter) => choices(filter.run || '', counts.runs);
export const stepChoices = (counts: CountsResult, filter: LogFilter) =>
  choices(stepKey(filter), Object.fromEntries(Object.entries(counts.steps).filter(([key]) => !filter.run || key.startsWith(`${filter.run}/`))), stepName);
export const sourceChoices = (counts: CountsResult, filter: LogFilter) =>
  choices(filter.source || '', counts.sources).sort((a, b) => a.value < b.value ? -1 : 1);

// How many filters are set among the controls that Filters shows and hides.
export function tuckedCount(filter: LogFilter, range: { app?: boolean; ui?: boolean; allSteps?: boolean; steps?: string[] } = { app: true, ui: true, allSteps: true }): number {
  return [filter.run, filter.step, filter.source, filter.events?.length, filter.sql, filter.from || filter.to, range.app === false, range.ui === false, range.allSteps === false && !range.steps?.length].filter(Boolean).length;
}
