import { answerPlace, sourceLabel, type QueueAddInput, type WaitingItem } from '../../../lib/queue';
import type { RunInput } from '../../../lib/runs';
import { blockedFile, hasNextRun, noRunReason, runNowFault, type NextRun } from '../../../lib/runs/nightly';
import type { Source } from '../../../lib/sources';

export type PromptOrigin = 'waiting' | 'upload' | 'history' | 'history_steps' | '';
export type StepSource = { id: string; detached: boolean };
export type RunChoice = 'immediate' | 'schedule' | 'draft';
export type DeviceChoice = { name: string; bytes: number; title: string };
export type PromptSourceGroup = {
  id: string; name: string; items: WaitingItem[]; listed: boolean;
  loading: boolean; error: string; errorCode: string;
};

export const fieldProblemCodes = new Set(['name_taken', 'invalid_name', 'name_required', 'invalid_prompt', 'invalid_files', 'too_large']);

// The choice that counts: the person's own, or the next scheduled run before they chose. One that is not possible
// counts as none, so that nothing is ever queued without a run or called a draft while a start takes it.
export function runChoice(chosen: RunChoice | '', next: NextRun, draftDisabled: boolean): RunChoice | '' {
  const choice = chosen || 'schedule';
  const possible = choice === 'schedule' ? hasNextRun(next) : choice === 'immediate' ? !runNowFault(next) : !draftDisabled;
  return possible ? choice : '';
}

export function draftProblem(item: WaitingItem | undefined, next: NextRun): string {
  if (item?.queued) return 'A copy is already queued. Remove it from the queue first.';
  if (item?.blocked) return blockedFile;
  if (item?.runs) return noRunReason(next) ? 'Files here run by their names. This one waits because no run is scheduled.'
    : 'Files here run by their names, so the next run takes it anyway.';
  return item?.runs === false && item.queued === false ? '' : 'Draft status is unknown. Check Waiting and try again.';
}

export function historyStepNames(value: string, serialized: boolean): string[] {
  if (!serialized) return value.split(',').filter(Boolean);
  try {
    const names: unknown = JSON.parse(value);
    return Array.isArray(names) && names.every((name) => typeof name === 'string') ? names : [];
  } catch {
    return [];
  }
}

export function answerPlaces(from: PromptOrigin, id: string, steps: string[], known: Record<string, StepSource> | null, sources: Source[]) {
  if (!from) return ['Pick a file first.'];
  if (from === 'upload') return ['An uploaded file has no source, so its answer stays in NightAgent.'];
  if (from === 'waiting') return [answerPlace(id, sources)];
  return known
    ? [...new Set(steps.map((step) => answerPlace(known[step]?.id ?? '', sources, known[step]?.detached)))]
    : ['Back to the source of each prompt.'];
}

export function sourceProblem(code: string, origin: PromptOrigin, source: string, sources: Source[]): string {
  const label = origin === 'waiting' ? sourceLabel(source, sources) : 'The source';
  return code === 'source_unavailable'
    ? `Nothing was scheduled. ${label} did not answer, so the file could not be copied. The queue is as it was. Try again in a moment.`
    : `Nothing was scheduled. ${label} is switched off or no longer set up.`;
}

type HistoryChoice = {
  origin: PromptOrigin; run: string; steps: string[]; edited: boolean; content: string;
};

type OriginChoice = HistoryChoice & {
  name: string; file: string; source: string; uploadContent: string;
};

function originInput(choice: OriginChoice): QueueAddInput | null {
  if (choice.origin === 'upload') return { name: choice.name, content: choice.uploadContent };
  if (choice.origin === 'waiting') return {
    source: choice.source, file: choice.file, ...(choice.name === choice.file ? {} : { name: choice.name })
  };
  if (choice.origin === 'history') return {
    ...(choice.name === choice.file ? {} : { name: choice.name }),
    history: { run: choice.run, step: choice.steps[0], ...(choice.edited ? { content: choice.content } : {}) }
  };
  if (choice.origin === 'history_steps') return { history_steps: { run: choice.run, steps: choice.steps } };
  return null;
}

export function immediateInput(choice: OriginChoice): RunInput | null {
  const direct = originInput(choice.origin === 'history' ? { ...choice, name: choice.file } : choice);
  return direct as RunInput | null;
}

export function queueInput(choice: OriginChoice & {
  newChain: boolean; after: string[];
}): QueueAddInput | null {
  const input = originInput(choice);
  if (!input) return null;
  return { ...input, ...(choice.newChain ? { new_chain: true } : { after: choice.after }) };
}

export function deviceChoice(name: string, content: string): DeviceChoice | null {
  if (!name) return null;
  const lines = content.replace(/^\uFEFF/, '').split(/\r?\n/);
  let first = 0;
  if (lines[0] === '---') {
    const end = lines.findIndex((line, index) => index > 0 && line === '---');
    first = end < 0 ? lines.length : end + 1;
  }
  let title = '';
  for (const line of lines.slice(first)) {
    title = line.trim().replace(/^#+\s*/, '').trim();
    if (title) break;
  }
  return { name, bytes: new TextEncoder().encode(content).byteLength, title };
}
