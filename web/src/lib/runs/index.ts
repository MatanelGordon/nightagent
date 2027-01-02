import { APIError, requestJSON } from '../api';
import type { ProjectChoice } from '../queue/types';
import type { Run } from '../timeline/run-data';

export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;
export type StartState = { ok: boolean; code?: string };
export type RerunInput =
  | { history: { run: string; step: string; content?: string } }
  | { history_steps: { run: string; steps: string[] } };
export type RunInput = (RerunInput
  | { name: string; content: string }
  | { source: string; file: string; name?: string }) & { project?: ProjectChoice };

const startText: Record<string, string> = {
  nothing_scheduled: 'The queue is empty. Add a prompt first.',
  run_active: 'A run is already in progress.',
  start_busy: 'NightAgent is still collecting prompts. Try again in a moment.',
  invalid_prompt: 'A prompt cannot run. Check it and try again.',
  start_failed: 'The run could not start. The Activity page has the details.',
  not_found: 'The saved prompt could not be found.',
  copy_missing: 'The saved prompt is no longer available.',
  too_large: 'The saved prompt is too large to run.',
  fault: 'NightAgent could not save its state. Restart it.'
};

export function startNow(fetcher?: Fetcher): Promise<Run> {
  return requestJSON<Run>('runs', { method: 'POST', body: {}, fetcher });
}

export function runImmediately(input: RunInput, fetcher?: Fetcher): Promise<Run & { behind?: string }> {
  return requestJSON<Run & { behind?: string }>('runs', { method: 'POST', body: input, fetcher });
}

export function startProblem(caught: unknown): { code: string; text: string } {
  const code = caught instanceof APIError ? caught.code : '';
  const invalidPrompt = code === 'invalid_prompt' && caught instanceof APIError
    ? caught.message.trim()
    : '';
  return {
    code,
    text: invalidPrompt || startText[code] || 'The run could not start. Try again or check the Activity page.'
  };
}

export function startReason(state?: StartState): string {
  if (!state || state.ok) return '';
  if (state.code === 'nothing_scheduled') return 'The queue is empty';
  if (state.code === 'run_active') return 'A run is in progress';
  if (state.code === 'fault') return startText.fault;
  return '';
}
