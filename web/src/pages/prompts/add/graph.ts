// What a new prompt can wait for, as a graph: the steps of unfinished runs, and right of them the prompts of the
// queue. Every one of them can be picked, also one that already has a next step. The words about where each one
// stands come from lib/runs/hours.
import { depths } from '../../../lib/flow/depth';
import { laneWait, laneWords, projectWait } from '../../../lib/flow/states';
import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
import { stepKey, type QueueEntry, type QueueState, type QueueStep } from '../../../lib/queue';
import { standing, stepStanding, type NextRun } from '../../../lib/runs/hours';
import { stepState } from '../../../lib/timeline/run-data';

const NEW = '__new-prompt';
const OWN_LANE = '__new';

// canWait says whether the queue or an unfinished run has anything a new prompt can wait for.
export const canWait = (state: QueueState) => state.entries.length > 0 || !!state.steps?.length;
// pickable are the ids of everything a new prompt can wait for.
export const pickable = (state: QueueState) => new Set([...(state.steps ?? []).map(stepKey), ...state.entries.map((entry) => entry.id)]);

const steps = (state: QueueState): QueueStep[] => state.steps ?? [];
// stands says where a step of a run stands. What a step that has not started waits for is told on the chain.
export const stands = (step: QueueStep, next: NextRun) => step.status !== 'queued' ? stepStanding(step, { after: [], paused: false }, next)
  : step.waits_for === 'lane' ? laneWait.text : step.waits_for === 'project' ? projectWait(step.behind).text : 'Waits in its run';
const stepLane = (step: QueueStep) => `step:${step.run}/${step.chain}`;
const entryName = (entry: QueueEntry) => `${entry.label} ${entry.name}`;
const nextEntries = (state: QueueState, id: string) => state.entries.filter((entry) => entry.after?.includes(id));

// listed names at most two of several, and counts the rest: "3a tests.md, 3b docs.md and 3 more".
function listed(names: string[]): string {
  if (names.length < 2) return names.join('');
  return names.length === 2 ? names.join(' and ') : `${names.slice(0, 2).join(', ')} and ${names.length - 2} more`;
}

// nextSteps are the names of what already waits for a pick, '' when nothing does.
export const nextSteps = (state: QueueState, id: string): string => {
  const step = steps(state).find((item) => stepKey(item) === id);
  return listed(step ? step.followed_by ?? [] : nextEntries(state, id).map(entryName));
};

// lineGoesOn is the pick whose chain a new prompt carries on, as NightAgent chooses it: the first prompt of the
// queue that nothing carries on yet, and behind steps of runs only the first without line_goes_on. With none, '',
// the prompt starts a chain of its own.
export function lineGoesOn(state: QueueState, picked: Set<string>): string {
  const entries = state.entries.filter((item) => picked.has(item.id));
  if (entries.length) return entries.find((item) => !nextEntries(state, item.id).some((next) => next.chain === item.chain))?.id ?? '';
  const step = steps(state).find((item) => picked.has(stepKey(item)) && !item.line_goes_on);
  return step ? stepKey(step) : '';
}

const parentKeys = (step: QueueStep) => (step.after ?? []).map((name) => stepKey({ run: step.run, step: name }));

// awaited are the picks and everything they wait for, directly or through others: the new prompt waits for it all.
function awaited(state: QueueState, picked: Set<string>): Set<string> {
  const parents = new Map([
    ...steps(state).map((step) => [stepKey(step), parentKeys(step)] as const),
    ...state.entries.map((entry) => [entry.id, [...(entry.after ?? []), ...(entry.after_steps ?? []).map(stepKey)]] as const)
  ]);
  const found = new Set(picked);
  // A set that grows while it is walked hands out what was added too.
  for (const id of found) for (const parent of parents.get(id) ?? []) found.add(parent);
  return found;
}

// splitHints says, for every pick that already has next steps, what one more means. It leaves out the next steps
// that the new prompt waits for itself, because it does not run beside them. takesTurns: the prompt works in a
// project, where prompts can wait for each other.
export function splitHints(state: QueueState, picked: Set<string>, takesTurns = false): string[] {
  const waited = awaited(state, picked);
  const besideStep = (step: QueueStep): string[] => {
    const names = step.followed_by ?? [];
    const ahead = state.entries.filter((entry) => entry.after_steps?.some((ref) => stepKey(ref) === stepKey(step)));
    // followed_by names the steps of the run first and then the prompts of the queue, which can have the same names.
    const inRun = names.slice(0, Math.max(0, names.length - ahead.length));
    return [...inRun.filter((name) => !waited.has(stepKey({ run: step.run, step: name }))), ...ahead.filter((entry) => !waited.has(entry.id)).map((entry) => entry.name)];
  };
  const besideEntry = (id: string) => nextEntries(state, id).filter((entry) => !waited.has(entry.id)).map(entryName);
  const hint = (name: string, beside: string[], run?: string): string[] => {
    const count = beside.length;
    if (!count) return [];
    const has = `${name} already has ${count === 1 ? 'a next step' : 'next steps'}: ${listed(beside)}.`;
    if (run) return [`${has} This prompt starts in the next run, after run ${run}.`];
    if (picked.size > 1) return [`${has} This prompt runs beside ${count === 1 ? 'it' : 'them'}, once everything it waits for has ended.`];
    const side = count === 1 ? 'Both start when it ends, side by side if a lane is free' : 'All start when it ends, side by side while lanes are free';
    const turns = count === 1 ? ' and they do not work in the same project' : ', but one after the other in the same project';
    return [`${has} ${side}${takesTurns ? turns : ''}.`];
  };
  return [
    ...steps(state).filter((step) => picked.has(stepKey(step))).flatMap((step) => hint(step.step, besideStep(step), step.run)),
    ...state.entries.filter((entry) => picked.has(entry.id)).flatMap((entry) => hint(entryName(entry), besideEntry(entry.id)))
  ];
}

export function graphLanes(state: QueueState, ownChain: boolean): ChainLane[] {
  const ofRuns = new Map(steps(state).map((step) => [stepLane(step), { id: stepLane(step), label: `Chain ${step.chain}`, summary: `run ${step.run}` }]));
  const lanes: ChainLane[] = [
    ...ofRuns.values(),
    ...state.chains.map((chain) => ({
      id: chain.id, label: `Chain ${chain.id}`, summary: `${chain.entries.length} ${chain.entries.length === 1 ? 'step' : 'steps'}`
    })),
    ...(ownChain ? [{ id: OWN_LANE, label: 'New chain', summary: 'the new prompt' }] : [])
  ];
  return lanes.map((lane, order) => ({ ...lane, order }));
}

// onLine are the ids of each line in their order: a step always stands right of the one before it on its line.
function onLine(ids: string[]): (id: string) => string[] {
  return (id) => ids.indexOf(id) > 0 ? [ids[ids.indexOf(id) - 1]] : [];
}

// stepParents are the listed steps of its own run that a step waits for, as its after names them.
const stepParents = (state: QueueState, step: QueueStep) => steps(state).filter((item) => parentKeys(step).includes(stepKey(item)));

function columnsOf(state: QueueState): Map<string, number> {
  const all = steps(state);
  const before = depths(all.map(stepKey), (id) => {
    const step = all.find((item) => stepKey(item) === id)!;
    return [...stepParents(state, step).map(stepKey), ...onLine(all.filter((item) => stepLane(item) === stepLane(step)).map(stepKey))(id)];
  });
  const ahead = depths(state.entries.map((entry) => entry.id), (id) => {
    const entry = state.entries.find((item) => item.id === id)!;
    return [...(entry.after ?? []), ...onLine(state.chains.find((chain) => chain.id === entry.chain)?.entries ?? [])(id)];
  });
  // The prompts of the queue stand right of the steps of the runs.
  const first = Math.max(-1, ...before.values()) + 1;
  return new Map([...before, ...[...ahead].map(([id, column]) => [id, column + first] as const)]);
}

export function graphNodes(state: QueueState, selected: Set<string>, ownChain: boolean, newName: string, next: NextRun): ChainNode[] {
  const columns = columnsOf(state);
  const running = steps(state).map((step): ChainNode => ({
    id: stepKey(step), lane: stepLane(step), order: columns.get(stepKey(step)) ?? 0, label: step.step, state: stepState(step.status),
    standing: stands(step, next), help: laneWords(step).help,
    selectable: true, selected: selected.has(stepKey(step)), pickLabel: `Run after ${step.step}`
  }));
  const ahead = state.chains.flatMap((chain) => chain.entries.map((id): ChainNode | null => {
    const entry = state.entries.find((item) => item.id === id);
    if (!entry) return null;
    const followers = nextEntries(state, id).map((item) => item.label);
    return {
      id, lane: entry.chain, order: columns.get(id) ?? 0, label: entryName(entry), state: 'queued',
      standing: standing(entry.when, next), summary: followers.length ? `runs before ${listed(followers)}` : entry.title || undefined,
      selectable: true, selected: selected.has(entry.id), pickLabel: `Run after ${entryName(entry)}`
    };
  })).filter((node): node is ChainNode => node !== null);
  const existing = [...running, ...ahead];
  if (!newName) return existing;
  const picks = existing.filter((node) => selected.has(node.id));
  const line = existing.find((node) => node.id === lineGoesOn(state, selected));
  // It stands right of what it waits for, and without a pick right of everything. It cannot be picked itself, so it
  // has no Pick button.
  return [...existing, {
    id: NEW, lane: ownChain ? OWN_LANE : line?.lane ?? OWN_LANE, order: Math.max(0, ...(picks.length ? picks : existing).map((node) => node.order + 1)),
    label: `new ${newName}`, state: 'queued',
    summary: selected.size > 1 ? 'new session · given every answer' : ownChain ? 'its own chain' : 'continues that chain'
  }];
}

// requires: the new prompt runs only if what it waits for succeeded, so its arrows are the special ones.
export function graphEdges(state: QueueState, selected: Set<string>, connectPrompt: boolean, requires = false): ChainEdge[] {
  const inRuns = steps(state).flatMap((step) => stepParents(state, step).map((parent): ChainEdge => ({
    id: `${stepKey(parent)}-${stepKey(step)}`, source: stepKey(parent), target: stepKey(step), state: 'queued', ...(step.requires_success ? { requires: true } : {})
  })));
  const listedSteps = new Set(steps(state).map(stepKey));
  const ahead = state.entries.flatMap((entry) => {
    const parents = [...(entry.after ?? []), ...(entry.after_steps ?? []).map(stepKey).filter((id) => listedSteps.has(id))];
    return parents.map((parent): ChainEdge => ({
      id: `${parent}-${entry.id}`, source: parent, target: entry.id, state: parents.length > 1 ? 'dependency' : 'queued',
      ...(entry.requires_success ? { requires: true } : {})
    }));
  });
  if (!connectPrompt) return [...inRuns, ...ahead];
  return [...inRuns, ...ahead, ...[...selected].map((parent): ChainEdge => ({ id: `${parent}-${NEW}`, source: parent, target: NEW, state: 'dependency', ...(requires ? { requires } : {}) }))];
}
