import { answerPlace, sourceLabel, type ProjectChoice, type QueueAddInput, type StepRef, type WaitingItem } from '../../../lib/queue';
import { readKey, type KeyValue } from '../../../lib/queue/front-matter';
import type { RunInput } from '../../../lib/runs';
import { blockedFile } from '../../../lib/runs/hours';
import type { Source } from '../../../lib/sources';
import type { HistoryDetail } from '../../runs/prompts/api';
import { ownOf, type Own } from '../project/choice';

export type PromptOrigin = 'waiting' | 'write' | 'upload' | 'history' | 'history_steps' | '';
export type StepSource = { id: string; detached: boolean };
export type DeviceChoice = { name: string; bytes: number; title: string };
export type PromptSourceGroup = {
  id: string; name: string; items: WaitingItem[]; listed: boolean;
  loading: boolean; error: string; errorCode: string;
};

export const fieldProblemCodes = new Set(['name_taken', 'invalid_name', 'name_required', 'invalid_prompt', 'invalid_files', 'too_large']);

// draftProblem says why a waiting file cannot be kept as a draft, or '' when it can.
export function draftProblem(item: WaitingItem | undefined): string {
  if (item?.queued) return 'A copy is already in the queue. Remove it from the queue first.';
  if (item?.blocked) return blockedFile;
  if (item?.runs) return 'Prompts here run by their names, so a start takes it anyway.';
  return item?.runs === false && item.queued === false ? '' : 'Draft status is unknown. Check Drafts and try again.';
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
  if (!from) return [];
  if (from === 'write' || from === 'upload') return [answerPlace('', sources)];
  if (from === 'waiting') return [answerPlace(id, sources)];
  return known
    ? [...new Set(steps.map((step) => answerPlace(known[step]?.id ?? '', sources, known[step]?.detached)))]
    : ['Back to the source of each prompt.'];
}

export function sourceProblem(code: string, origin: PromptOrigin, source: string, sources: Source[]): string {
  const label = origin === 'waiting' ? sourceLabel(source, sources) : 'The source';
  return code === 'source_unavailable'
    ? `Nothing was added. ${label} did not answer, so the file could not be copied. The queue is as it was. Try again in a moment.`
    : `Nothing was added. ${label} is switched off or no longer set up.`;
}

type HistoryChoice = {
  origin: PromptOrigin; run: string; steps: string[]; edited: boolean; content: string;
};

type OriginChoice = HistoryChoice & {
  name: string; file: string; source: string; uploadContent: string; project?: ProjectChoice;
};

function originInput(choice: OriginChoice): QueueAddInput | null {
  const input = originBody(choice);
  return input && choice.project ? { ...input, project: choice.project } : input;
}

function originBody(choice: OriginChoice): QueueAddInput | null {
  if (choice.origin === 'upload' || choice.origin === 'write') return { name: choice.name, content: choice.uploadContent };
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

// A prompt that waits for nothing starts a chain of its own: the API calls that new_chain.
// requiresSuccess is sent only with something to wait for, and only when the person chose it, on or off: without
// it NightAgent takes the value of the prompt's own front matter or of the step of the old run, else off.
export function queueInput(choice: OriginChoice & { after: string[]; afterSteps?: StepRef[]; requiresSuccess?: boolean }): QueueAddInput | null {
  const input = originInput(choice);
  if (!input) return null;
  if (!choice.after.length && !choice.afterSteps?.length) return { ...input, new_chain: true };
  return {
    ...input, after: choice.after, ...(choice.afterSteps?.length ? { after_steps: choice.afterSteps } : {}),
    ...(choice.requiresSuccess === undefined ? {} : { requires_success: choice.requiresSuccess })
  };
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

// What is known of the text of the prompt: what was written or dropped, the waiting file once it was read, and for
// a step of an old run the text that is edited, else the kept one. null: not known.
export type PromptTexts = { text: string; waiting: string | undefined; detail: HistoryDetail | undefined; edited: string | null };

export function knownText(origin: PromptOrigin, texts: PromptTexts): string | null {
  if (origin === 'write' || origin === 'upload') return texts.text;
  if (origin === 'waiting') return texts.waiting ?? null;
  if (origin === 'history') return texts.edited ?? texts.detail?.content ?? null;
  return null;
}

export const namesOutputDir = (text: string | null): boolean => {
  const key = text === null ? undefined : readKey(text, 'output_dir');
  return key?.state === 'set' && key.value !== '';
};

// A key without a value names no project, the same as no key.
const named = (key: KeyValue) => key.state === 'missing' ? '' : key.state === 'set' ? key.value : null;

// ownProject is what decides where the prompt works while nothing is picked. For a step of an old run that is the
// project it ran in, unless the edited text names another one: then the text decides, as the service does.
export function ownProject(origin: PromptOrigin, texts: PromptTexts): Own {
  if (origin === 'write' || origin === 'upload') return ownOf(readKey(texts.text, 'project'));
  if (origin === 'waiting') return texts.waiting === undefined ? { id: null, from: 'prompt' } : ownOf(readKey(texts.waiting, 'project'));
  if (origin !== 'history' || !texts.detail) return { id: null, from: 'run' };
  const edited = texts.edited === null ? undefined : readKey(texts.edited, 'project');
  if (edited && named(edited) !== named(readKey(texts.detail.content ?? '', 'project'))) return ownOf(edited);
  return { id: texts.detail.project?.id ?? '', from: 'run' };
}
