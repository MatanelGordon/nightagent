import type { StepBehind, WaitsFor } from '../flow/types';

// run: a step that made no attempt before the working hours closed and went on in the chain.
export type QueueOrigin = 'upload' | 'source' | 'history' | 'import' | 'upgrade' | 'run';
// A step of a run, and the one name it has wherever a page lists or links it.
export type StepRef = { run: string; step: string };
export const stepKey = (ref: StepRef) => `${ref.run}/${ref.step}`;

// When a prompt of the chain starts, or what it waits for, as NightAgent says it (docs/API.md).
export type When = {
  code: 'next' | 'after' | 'hours' | 'retry' | 'blocked' | 'none';
  // at: when the working hours open for it, or when a failed start is tried again.
  at?: string;
  // behind: the unfinished run it starts after.
  behind?: string;
  // after: the prompts of the chain and the steps of runs it waits for.
  after?: string[];
  issue?: string;
  // step: the step of a run that the issue is about. retry: that step can be retried in its run.
  step?: StepRef;
  retry?: boolean;
  // reason: why a step it waits for holds it, such as parent_failed (docs/API.md).
  reason?: string;
};

// A step of an unfinished run that a new prompt can wait for. after: the file names of the steps of its own run that
// it waits for. followed_by: the file names of the steps of its run and then of the prompts of the queue that wait
// for it, for words only, because a prompt can have the file name of a step. line_goes_on: something carries on its
// line already, so a new prompt does not. waits_for: it is ready and waits only for a free lane, or it is
// running and waits until its output folder answers; project: another step holds its folder (behind).
export type QueueStep = StepRef & {
  chain: string; number: number; status: string; started?: string; next?: string; requires_success: boolean;
  after?: string[]; followed_by?: string[]; line_goes_on?: true; waits_for?: WaitsFor; behind?: StepBehind;
};

// The project chosen beside the text of a prompt (docs/API.md). prompt: the front matter decides, as without a choice.
export type ProjectChoice = { use: 'prompt' } | { use: 'none' } | { use: 'project'; id: string };

export type QueueEntry = {
  id: string;
  name: string;
  chain: string;
  label: string;
  title?: string;
  after?: string[];
  // after_steps: the steps of runs it waits for.
  after_steps?: StepRef[];
  // requires_success: it runs only if every step it waits for succeeded; otherwise it also runs after a failure.
  requires_success?: boolean;
  // last: nothing in the queue waits for it. Every prompt can be picked, last or not.
  last: boolean;
  when?: When;
  digest: string;
  bytes: number;
  added: string;
  from: QueueOrigin;
  source?: string;
  // detached: its source was removed, so its answer is not copied back.
  detached?: boolean;
  file?: string;
  rerun_of?: { run: string; step: string; edited?: boolean };
  // went_on: the step that made no attempt before the working hours closed and goes on as this prompt.
  went_on?: StepRef;
  // line: the line of an earlier run it carries on, which names its {branch}.
  line?: { run: string; chain: string };
  // project: the choice beside its text, left out when the front matter decides.
  project?: ProjectChoice;
  links: { raw: string };
};

export type QueueChain = { id: string; entries: string[] };
export type QueueState = {
  revision: string;
  chains: QueueChain[];
  entries: QueueEntry[];
  // steps: the steps of unfinished runs that a new prompt can wait for.
  steps?: QueueStep[];
  // runs counts the Inbox files that a start takes by their names; waiting counts all of them.
  by_name: { source: string; waiting: number; runs?: number };
  issue: unknown;
};

export type WaitingItem = {
  name: string;
  bytes: number;
  modified: string;
  title: string;
  issue: string;
  queued: boolean;
  // runs: a start takes this file by its name.
  runs?: boolean;
  blocked?: boolean;
};
export type WaitingList = { source: string; by_name: boolean; items: WaitingItem[] };

export type QueueEntryDetail = QueueEntry & {
  content: string | null;
  utf8: boolean;
  too_large?: boolean;
  options: Record<string, unknown>;
};

export type QueueHistory = { run: string; step: string; content?: string };
export type QueueHistorySteps = { run: string; steps: string[] };
export type QueueAddInput = {
  name?: string;
  content?: string;
  source?: string;
  file?: string;
  history?: QueueHistory;
  history_steps?: QueueHistorySteps;
  after?: string[];
  after_steps?: StepRef[];
  requires_success?: boolean;
  new_chain?: boolean;
  // project: left out, the text decides, or for a prompt of an old run what its step had.
  project?: ProjectChoice;
};
// warnings: what is wrong with a project now and can be right again when the prompt starts.
export type QueueAddResult = { entry?: QueueEntry; entries?: QueueEntry[]; queue: QueueState; warnings?: string[] };
export type QueueImportResult = { entries: QueueEntry[]; queue: QueueState };
export type QueueDraftsResult = { drafts: { source: string; name: string }[]; queue: QueueState; warnings?: string[] };
