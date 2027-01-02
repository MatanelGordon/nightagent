import { findSource, keepsAnswers, sourceLabel, storedSource } from '../../lib/queue';
import { clock, plural } from '../../lib/format';
import { getSources, type Fetcher, type Source } from '../../lib/sources';
import { formatInstant, isTerminal, isTime } from '../../lib/timeline/run-data';
import type { HistoryStep } from './presentation';

export type CopyKind = 'none' | 'waiting' | 'held' | 'copying' | 'copied' | 'failed' | 'stopped' | 'skipped';
export type CopyView = { kind: CopyKind; text: string; detail: string; canCopy: boolean };

// CopyAttempt is a Copy now of the person: whether it is under way, and why the last one was refused.
export type CopyAttempt = { busy: boolean; problem: string };

// RunSources is null until asked. items is null when the service could not list them: the copies are then shown
// with the source's ID, and only a source that is off cannot be told apart. With only the inbox left, items is that
// one: an old run then still says that its source was removed.
export type RunSources = { items: Source[] | null };

// Only a step of another source than the inbox has anything to show, so other runs never ask for the sources.
export const hasForeignSteps = (steps: HistoryStep[]) => steps.some((step) => storedSource(step.source) !== '' || !!step.publish);

export async function loadRunSources(previous: RunSources | null, fetcher?: Fetcher): Promise<RunSources> {
  try {
    const { items } = await getSources(fetcher);
    return { items: Array.isArray(items) ? items : [] };
  }
  catch { return previous ?? { items: null }; }
}

export const showsCopies = (steps: HistoryStep[], sources: RunSources | null) =>
  sources !== null && hasForeignSteps(steps);

export const stepSource = (step: HistoryStep) => storedSource(step.source);
export const stepSourceLabel = (step: HistoryStep, sources: Source[] | null) => sourceLabel(stepSource(step), sources ?? [], step.detached);

export function copyView(step: HistoryStep, sources: Source[] | null, now = Date.now(), timeZone?: string): CopyView {
  const view = (kind: CopyKind, text: string, detail = '', canCopy = false): CopyView => ({ kind, text, detail, canCopy });
  const id = stepSource(step);
  if (id === '') return view('none', 'Stays in NightAgent');
  const source = findSource(id, sources ?? []);
  const publish = step.publish;
  if (publish?.state === 'done') return view('copied', isTime(publish.at) ? `Copied ${formatInstant(publish.at, { timeZone })}` : 'Copied');
  if (step.detached || (sources !== null && !source)) return view('skipped', 'Not copied · source removed');
  if (!publish) {
    if (source && !keepsAnswers(source)) return view('none', 'Stays in NightAgent');
    return view('none', isTerminal(step.status) ? 'Nothing to copy' : 'After the step ends');
  }
  if (publish.state === 'publishing') return view('copying', 'Copying…');
  if (publish.state === 'skipped') return view('skipped', 'Not copied', publish.error);
  // NightAgent gave up on this copy. Nothing waits, so an off source does not hold it: only Copy now is refused then.
  if (publish.state === 'failed') return view('stopped', `Copy failed · stopped after ${plural(publish.tries, 'try', 'tries')}`, publish.error ?? '', !source || source.enabled);
  const detail = publish.error ? (publish.tries > 0 ? `Tried ${plural(publish.tries, 'time')}: ${publish.error}` : publish.error) : '';
  if (source && !source.enabled) return view('held', `Waits · ${sourceLabel(id, sources ?? [])} is off`, detail);
  const next = isTime(publish.next) && new Date(publish.next!).valueOf() > now ? ` · next try ${clock(publish.next!, { timeZone })}` : '';
  if (detail) return view('failed', `Copy failed${next || ' · trying again'}`, detail, true);
  return view('waiting', next ? `Waiting${next}` : 'Waiting to be copied', '', true);
}

// copyNotes says above the steps which answers are not at their source yet, one sentence for each source.
export function copyNotes(steps: HistoryStep[], sources: Source[] | null): string[] {
  const counts = new Map<string, { label: string; kind: 'failed' | 'stopped' | 'held'; count: number; off: boolean }>();
  for (const step of steps) {
    const { kind, canCopy } = copyView(step, sources);
    if (kind !== 'failed' && kind !== 'stopped' && kind !== 'held') continue;
    const key = `${kind}/${stepSource(step)}`;
    counts.set(key, { label: stepSourceLabel(step, sources), kind, count: (counts.get(key)?.count ?? 0) + 1, off: kind === 'stopped' && !canCopy });
  }
  return [...counts.values()].map(({ label, kind, count, off }) => {
    const answers = plural(count, 'answer');
    const them = count === 1 ? 'it' : 'them';
    // Copy now is refused while the source is off, and a switch-on does not try a copy that gave up.
    if (kind === 'stopped' && off) return `${answers} could not be copied to ${label}, and NightAgent stopped trying. You can read ${them} here; switch ${label} on first, then use Copy now.`;
    if (kind === 'stopped') return `${answers} could not be copied to ${label}, and NightAgent stopped trying. You can read ${them} here; use Copy now to try again when ${label} works.`;
    return kind === 'failed'
      ? `${answers} could not be copied to ${label} yet. You can read ${them} here; NightAgent keeps trying.`
      : `${answers} ${count === 1 ? 'waits' : 'wait'} because ${label} is switched off. ${count === 1 ? 'It is' : 'They are'} copied when it is on again.`;
  });
}
