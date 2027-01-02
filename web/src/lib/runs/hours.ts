// When things run, in words. NightAgent decides it and says it in /api/status and /api/queue: nothing here
// computes a time. Every page takes its words about it from this file.
import { flowStates, folderWait, laneWait, projectWait } from '../flow/states';
import type { StepBehind, WaitsFor } from '../flow/types';
import { near, nightly } from '../format';
import type { WaitingItem, When } from '../queue/types';
import type { StatusResponse } from '../timeline/run-data';

export type Nightly = {
  ok: boolean;
  code?: 'no_days' | 'fault';
  // behind is the unfinished run that the chain waits behind.
  behind?: string;
  // missed are the last working hours that passed while NightAgent was not running.
  missed?: { at: string; code: string };
};
// The working hours: whether they are open now, when they close, when they open next, and the rows in force
// ("Sun-Thu 18:30-07:30").
export type Hours = { open: boolean; closes?: string; opens?: string; windows?: string[] };
// What a page knows about the working hours. read: the status was read at least once. at: when they open next.
export type NextRun = { read: boolean; at: string; timezone: string; nightly?: Nightly; hours?: Hours };
// When a prompt runs, in words. Only when nothing starts it there is a reason.
export type RunState = { text: string; reason: string };

export const noNextRun: NextRun = { read: false, at: '', timezone: '' };
export const unreadRun = 'The working hours could not be read.';
export const nothingStartsIt = 'Nothing starts it';

const noRunReasons: Record<string, string> = {
  no_days: 'No weekday is chosen for the working hours.',
  fault: 'NightAgent could not save its state. Restart it; the Activity page has the details.'
};

const validTime = (value?: string | null) => !!value && !value.startsWith('0001-');

export function nextRunOf(status: StatusResponse): NextRun {
  const at = validTime(status.next) ? status.next ?? '' : '';
  return { read: true, at, timezone: status.timezone ?? '', nightly: status.nightly, ...(status.hours ? { hours: status.hours } : {}) };
}

const dayAndTime = (at: string | undefined, next: NextRun) => nightly(at, { timeZone: next.timezone });
const timeNear = (at: string | undefined, next: NextRun, now?: number) => near(at, { timeZone: next.timezone }, now);
const listed = (names: string[] = []) => names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;

// stepTitle names a step as the service does in a sentence: its file without the extension.
export const stepTitle = (name: string) => name.replace(/\.[^./]+$/, '');

export const hasNextRun = (next: NextRun): boolean => next.read && next.at !== '';
export const runTime = (next: NextRun): string => dayAndTime(next.at, next);

export function noRunReason(next: NextRun): string {
  if (!next.read || hasNextRun(next)) return '';
  return noRunReasons[next.nightly?.code ?? ''] ?? 'No working hours are set.';
}

export const runNowFault = (next: NextRun) => next.nightly?.code === 'fault' ? noRunReasons.fault : '';

export function missedText(next: NextRun): string {
  const missed = next.nightly?.missed;
  return missed ? `NightAgent was not running in the working hours of ${dayAndTime(missed.at, next)}, so nothing started then.` : '';
}

// hoursText says whether prompts start by themselves now, and until or from when.
export function hoursText(next: NextRun, now?: number): string {
  if (!next.read) return unreadRun;
  if (next.hours?.open) return next.hours.closes && !allDay(next)
    ? `Queued prompts start immediately. Working hours close at ${timeNear(next.hours.closes, next, now)}.`
    : 'Queued prompts start immediately.';
  return hasNextRun(next) ? `Queued prompts start ${runTime(next)}.` : noRunReason(next);
}

// rowText says a row of the working hours in words: "Sun–Thu 18:30–07:30", "Fri–Sat 24 hours from 09:00".
export function rowText(row: string): string {
  const allDay = /^(.*) (\d\d:\d\d)-\2$/.exec(row);
  return (allDay ? `${allDay[1]} 24 hours from ${allDay[2]}` : row).replaceAll('-', '–');
}
export const rowsText = (rows: string[]): string => rows.map(rowText).join(', ');
// weekText says the working hours of the whole week, '' when the status gave none.
const allDay = (next: NextRun): boolean => (next.hours?.windows ?? []).some((row) => /^Every day (?:00:00-23:59|(\d\d:\d\d)-\1)$/.test(row));
export const weekText = (next: NextRun): string => allDay(next) ? 'Every day, all day' : rowsText(next.hours?.windows ?? []);

// standing says where a prompt of the chain stands, in a few words.
export function standing(when: When | undefined, next: NextRun, now?: number): string {
  switch (when?.code) {
    case 'next': return 'Next';
    case 'after': return `After ${listed(when.after)}`;
    case 'hours': return dayAndTime(when.at, next);
    case 'retry': return `Tries again ${timeNear(when.at, next, now)}`;
    // A step it waits for that will not be done says so by itself: "tests failed".
    case 'blocked': return when.step ? when.issue ?? '' : `Cannot run: ${when.issue}`;
    case 'none': return nothingStartsIt;
    default: return '';
  }
}

// starts says the same to the person who adds the prompt, as a sentence.
export function starts(when: When | undefined, next: NextRun, now?: number): string {
  switch (when?.code) {
    case 'next': return when.behind ? `Starts after run ${when.behind}.` : 'Starts right away.';
    case 'after': return `Starts after ${listed(when.after)}.`;
    case 'hours': return `Starts ${dayAndTime(when.at, next)}, when working hours begin.`;
    case 'retry': return `Its start failed. NightAgent tries again ${timeNear(when.at, next, now)}.`;
    case 'blocked': return when.step ? `It waits for a step that will not be done: ${when.issue}.` : `It cannot run: ${when.issue}`;
    case 'none': return `${nothingStartsIt}. ${noRunReason(next)}`.trim();
    default: return '';
  }
}

type StandingStep = { status: string; started?: string; finished?: string; next?: string; waits_for?: WaitsFor; behind?: StepBehind };

// stepStanding says where a step of a run stands. after: the steps it still waits for.
export function stepStanding(step: StandingStep, run: { after: string[]; paused: boolean }, next: NextRun, now?: number): string {
  const at = (value?: string) => validTime(value) ? ` ${timeNear(value, next, now)}` : '';
  switch (step.status) {
    case 'done': return `Done${at(step.finished)}`;
    case 'failed': return `Failed${at(step.finished)}`;
    case 'canceled': return `Canceled${at(step.finished)}`;
    case 'skipped': return 'Skipped';
    case 'not_started': return 'Not started';
    case 'moved': return flowStates.moved.word;
    case 'running': return step.waits_for === 'folder' ? folderWait.text : `Running since${at(step.started)}`;
    case 'waiting_for_budget': return validTime(step.next) ? `Waits for the usage limit until${at(step.next)}` : 'Waits for the usage limit';
    case 'retrying': return validTime(step.next) ? `Tries again${at(step.next)}` : 'Tries again soon';
    default: return run.after.length ? `After ${listed(run.after)}` : run.paused ? 'Paused' : step.waits_for === 'lane' ? laneWait.text : step.waits_for === 'project' ? projectWait(step.behind).text : 'Next';
  }
}

// planned is what to say when working hours will come.
function runState(next: NextRun, planned: string): RunState {
  const reason = noRunReason(next);
  return { text: !next.read ? unreadRun : reason ? nothingStartsIt : planned, reason };
}

export const blockedFile = 'The name fits, but a start would skip this file for now.';

// A file that runs by its name starts when the working hours open, or earlier with a prompt of the chain.
// A plain draft has no text: every row of the Drafts tab is one, so the word would say nothing.
export function waitingState(item: Pick<WaitingItem, 'queued' | 'runs' | 'blocked'>, next: NextRun): RunState {
  if (item.queued) return { text: 'copy in the queue', reason: '' };
  if (item.blocked) return { text: blockedFile, reason: '' };
  return item.runs ? runState(next, `Starts ${runTime(next)}`) : { text: '', reason: '' };
}
