import type { LogRange } from '../engine';

const DAY = 86_400_000;
const FRESH_LEAST = 60_000;
const FRESH_MOST = 5 * 60_000;
const relativePresets = new Set(['quarter', 'hour', 'six-hours', 'day', 'week']);
const durations: Record<string, number> = {
  quarter: 15 * 60_000,
  hour: 3_600_000,
  'six-hours': 6 * 3_600_000,
  day: DAY,
  week: 7 * DAY
};
const sourceNames = ['system', 'ui', 'agent'] as const;
const keys = new Set(['range', 'sources', 'from', 'to']);

type LastRun = { from: number; to: number | null } | undefined;

export function sameAddressRange(left: LogRange | null | undefined, right: LogRange): boolean {
  if (!left
    || Boolean(left.app) !== Boolean(right.app)
    || Boolean(left.ui) !== Boolean(right.ui)
    || Boolean(left.allSteps) !== Boolean(right.allSteps)
    || String(left.preset || '') !== String(right.preset || '')
    || String(left.zone || '') !== String(right.zone || '')
    || (left.steps || []).join('\n') !== (right.steps || []).join('\n')) return false;
  if (relativePresets.has(String(right.preset))) {
    // "Last 15 minutes" read two hours ago is no longer the last 15 minutes. A short visit to another page keeps the rows:
    // the end may be a tenth of the range old, at least one minute and at most five.
    const loadedTo = left.to === null || left.to === undefined || left.to === '' ? NaN : Number(left.to);
    const wantedTo = right.to === null || right.to === undefined || right.to === '' ? NaN : Number(right.to);
    const fresh = Math.min(FRESH_MOST, Math.max(FRESH_LEAST, durations[String(right.preset)] / 10));
    return !Number.isFinite(loadedTo) || !Number.isFinite(wantedTo) || Math.abs(wantedTo - loadedTo) <= fresh;
  }
  return Number(left.from) === Number(right.from) && String(left.to ?? '') === String(right.to ?? '');
}

function sources(value: string | undefined): Pick<LogRange, 'app' | 'ui' | 'allSteps' | 'steps'> | null {
  const chosen = value === undefined ? [...sourceNames] : value.split(',');
  if (!chosen.length || chosen.some((name) => !sourceNames.includes(name as typeof sourceNames[number])) || new Set(chosen).size !== chosen.length) return null;
  return {
    app: chosen.includes('system'),
    ui: chosen.includes('ui'),
    allSteps: chosen.includes('agent'),
    steps: []
  };
}

function iso(value: string | undefined): number {
  if (!value) return NaN;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && new Date(parsed).toISOString() === value ? parsed : NaN;
}

export function rangeFromAddress(params: Record<string, string>, zone: string, lastRun: LastRun, now = Date.now()): LogRange | null {
  if (Object.keys(params).some((name) => !keys.has(name))) return null;
  const selected = sources(params.sources);
  if (!selected) return null;
  const preset = params.range || 'day';
  if (preset === 'custom') {
    const from = iso(params.from);
    const to = params.to === undefined ? null : iso(params.to);
    if (!Number.isFinite(from) || from > now || to !== null && (!Number.isFinite(to) || from >= to || to > now)) return null;
    return { from, to, ...selected, preset, zone };
  }
  if (params.from !== undefined || params.to !== undefined) return null;
  if (preset === 'run') return lastRun ? { ...lastRun, ...selected, steps: [], preset, zone } : null;
  const duration = durations[preset];
  if (!duration) return null;
  return { from: now - duration, to: now, ...selected, preset, zone };
}

export function logsHash(range: LogRange): string {
  if ((range.steps || []).length) return '#activity';
  const query = new URLSearchParams();
  const preset = range.preset || 'custom';
  if (preset !== 'day') query.set('range', preset);
  if (preset === 'custom') {
    const from = Number(range.from);
    if (!Number.isFinite(from)) return '#activity';
    query.set('from', new Date(from).toISOString());
    if (range.to !== null && range.to !== undefined && range.to !== '') {
      const to = Number(range.to);
      if (!Number.isFinite(to) || from >= to) return '#activity';
      query.set('to', new Date(to).toISOString());
    }
  }
  const selected = [range.app && 'system', range.ui && 'ui', range.allSteps && 'agent'].filter(Boolean) as string[];
  if (!selected.length) return '#activity';
  if (selected.length !== sourceNames.length) query.set('sources', selected.join(','));
  const text = query.toString().replaceAll('%2C', ',');
  return text ? `#activity?${text}` : '#activity';
}
