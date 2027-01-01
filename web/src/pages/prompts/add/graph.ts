// What a new prompt can wait for, as a graph: the steps of unfinished runs that can be picked, and right of them
// the prompts of the chain. The words about where each one stands come from lib/runs/hours.
import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
import { stepKey, type QueueEntry, type QueueState, type QueueStep } from '../../../lib/queue';
import { standing, stepStanding, type NextRun } from '../../../lib/runs/hours';
import { stepState } from '../../../lib/timeline/run-data';

const NEW = '__new-prompt';

// canWait says whether the chain or an unfinished run has anything a new prompt can wait for.
export const canWait = (state: QueueState) => state.entries.some((entry) => entry.last) || !!state.steps?.length;
// pickable are the ids of everything a new prompt can wait for.
export const pickable = (state: QueueState) => new Set([...(state.steps ?? []).map(stepKey), ...state.entries.filter((entry) => entry.last).map((entry) => entry.id)]);

const steps = (state: QueueState): QueueStep[] => state.steps ?? [];
// stands says where a step of a run stands. What a step that has not started waits for is told on the chain.
export const stands = (step: QueueStep, next: NextRun) => step.status === 'queued' ? 'Waits in its run' : stepStanding(step, { after: [], paused: false }, next);
const stepLane = (step: QueueStep) => `step:${stepKey(step)}`;

export function graphLanes(state: QueueState, ownChain: boolean): ChainLane[] {
  const lanes: ChainLane[] = [
    ...steps(state).map((step) => ({ id: stepLane(step), label: `Chain ${step.chain}`, summary: `run ${step.run}` })),
    ...state.chains.map((chain) => ({
      id: chain.id, label: `Chain ${chain.id}`, summary: `${chain.entries.length} ${chain.entries.length === 1 ? 'step' : 'steps'}`
    })),
    ...(ownChain ? [{ id: '__new', label: 'New chain', summary: 'the new prompt' }] : [])
  ];
  return lanes.map((lane, order) => ({ ...lane, order }));
}

export function graphNodes(state: QueueState, selected: Set<string>, ownChain: boolean, newName: string, next: NextRun): ChainNode[] {
  const running = steps(state).map((step): ChainNode => ({
    id: stepKey(step), lane: stepLane(step), order: 0, label: step.step, state: stepState(step.status),
    standing: stands(step, next),
    selectable: true, selected: selected.has(stepKey(step)), pickLabel: `Run after ${step.step}`
  }));
  // The prompts of the chain stand right of the steps that already run.
  const first = running.length ? 1 : 0;
  const ahead = state.chains.flatMap((chain) => chain.entries.map((id, order): ChainNode | null => {
    const entry = state.entries.find((item) => item.id === id);
    return entry ? {
      id, lane: entry.chain, order: order + first, label: `${entry.label} ${entry.name}`, state: 'queued',
      standing: standing(entry.when, next), summary: entry.last ? entry.title || undefined : `runs before ${nextLabel(state, entry)}`,
      selectable: entry.last, selected: selected.has(entry.id), pickLabel: `Run after ${entry.label} ${entry.name}`
    } : null;
  })).filter((node): node is ChainNode => node !== null);
  const existing = [...running, ...ahead];
  if (!newName) return existing;
  const parent = existing.find((node) => selected.has(node.id));
  // The new prompt cannot be picked itself, so it has no Pick button.
  return [...existing, {
    id: NEW, lane: ownChain ? '__new' : parent?.lane ?? existing[0]?.lane ?? '__new', order: Math.max(0, ...existing.map((node) => node.order + 1)),
    label: `new ${newName}`, state: 'queued',
    summary: ownChain ? 'its own chain' : selected.size > 1 ? 'new session · given every answer' : 'continues that chain'
  }];
}

// requires: the new prompt runs only if what it waits for succeeded, so its arrows are the special ones.
export function graphEdges(state: QueueState, selected: Set<string>, connectPrompt: boolean, requires = false): ChainEdge[] {
  const existing = state.entries.flatMap((entry) => (entry.after ?? []).map((parent) => ({
    id: `${parent}-${entry.id}`, source: parent, target: entry.id,
    state: (entry.after?.length ?? 0) > 1 ? 'dependency' as const : 'queued' as const,
    ...(entry.requires_success ? { requires: true } : {})
  })));
  if (!connectPrompt) return existing;
  return [...existing, ...[...selected].map((parent) => ({ id: `${parent}-${NEW}`, source: parent, target: NEW, state: 'dependency' as const, ...(requires ? { requires } : {}) }))];
}

function nextLabel(state: QueueState, entry: QueueEntry) {
  return state.entries.find((candidate) => candidate.after?.includes(entry.id))?.label ?? 'the next step';
}
