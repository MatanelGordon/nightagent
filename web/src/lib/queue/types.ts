export type QueueOrigin = 'upload' | 'source' | 'history' | 'import' | 'upgrade';

// When a prompt of the chain starts, or what it waits for, as NightAgent says it (docs/API.md).
export type When = {
  code: 'next' | 'after' | 'hours' | 'retry' | 'blocked' | 'none';
  // at: when the working hours open for it, or when a failed start is tried again.
  at?: string;
  // behind: the unfinished run it starts after.
  behind?: string;
  // after: the prompts of the chain it waits for.
  after?: string[];
  issue?: string;
};

export type QueueEntry = {
  id: string;
  name: string;
  chain: string;
  label: string;
  title?: string;
  after?: string[];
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
  links: { raw: string };
};

export type QueueChain = { id: string; entries: string[] };
export type QueueState = {
  revision: string;
  chains: QueueChain[];
  entries: QueueEntry[];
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
  new_chain?: boolean;
};
export type QueueAddResult = { entry?: QueueEntry; entries?: QueueEntry[]; queue: QueueState };
export type QueueImportResult = { entries: QueueEntry[]; queue: QueueState };
export type QueueDraftsResult = { drafts: { source: string; name: string }[]; queue: QueueState };
