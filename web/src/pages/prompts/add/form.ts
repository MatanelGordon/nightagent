import { answerPlace, sourceLabel, type QueueAddInput } from '../../../lib/queue';
import type { RunInput } from '../../../lib/runs';
import type { Source } from '../../../lib/sources';

export type PromptOrigin = 'waiting' | 'upload' | 'history' | 'history_steps' | '';
export type StepSource = { id: string; detached: boolean };
export type RunChoice = 'immediate' | 'schedule' | 'wait';

export const fieldProblemCodes = new Set(['name_taken', 'invalid_name', 'name_required', 'invalid_prompt', 'invalid_files', 'too_large']);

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

export function immediateInput(choice: HistoryChoice & {
  name: string; file: string; source: string; uploadContent: string;
}): RunInput | null {
  if (choice.origin === 'upload') return { name: choice.name, content: choice.uploadContent };
  if (choice.origin === 'waiting') return {
    source: choice.source, file: choice.file, ...(choice.name === choice.file ? {} : { name: choice.name })
  };
  if (choice.origin === 'history') return {
    history: { run: choice.run, step: choice.steps[0], ...(choice.edited ? { content: choice.content } : {}) }
  };
  if (choice.origin === 'history_steps') return { history_steps: { run: choice.run, steps: choice.steps } };
  return null;
}

export function queueInput(choice: HistoryChoice & {
  name: string; file: string; source: string; uploadContent: string; uploadAsContent: boolean;
  newChain: boolean; after: string[];
}): QueueAddInput | null {
  let input: QueueAddInput;
  if (choice.origin === 'upload' || choice.uploadAsContent) input = { name: choice.name, content: choice.uploadContent };
  else if (choice.origin === 'waiting') input = { name: choice.name === choice.file ? undefined : choice.name, source: choice.source, file: choice.file };
  else if (choice.origin === 'history') input = {
    name: choice.name === choice.file ? undefined : choice.name,
    history: { run: choice.run, step: choice.steps[0], ...(choice.edited ? { content: choice.content } : {}) }
  };
  else if (choice.origin === 'history_steps') input = { history_steps: { run: choice.run, steps: choice.steps } };
  else return null;
  return { ...input, ...(choice.newChain ? { new_chain: true } : { after: choice.after }) };
}
