import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
import type { QueueEntry, QueueState } from '../../../lib/queue';

export function graphLanes(state: QueueState, ownChain: boolean): ChainLane[] {
  const lanes = state.chains.map((chain, order) => ({
    id: chain.id, label: `Chain ${chain.id}`,
    summary: `${chain.entries.length} ${chain.entries.length === 1 ? 'step' : 'steps'}`, order
  }));
  if (ownChain) lanes.push({ id: '__new', label: 'New chain', summary: 'the new prompt', order: lanes.length });
  return lanes;
}

export function graphNodes(state: QueueState, selected: Set<string>, ownChain: boolean, newName: string): ChainNode[] {
  const existing = state.chains.flatMap((chain) => chain.entries.map((id, order): ChainNode | null => {
    const entry = state.entries.find((item) => item.id === id);
    return entry ? {
      id, lane: entry.chain, order, label: `${entry.label} ${entry.name}`, state: 'queued',
      summary: entry.last ? 'last step · can be picked' : `runs before ${nextLabel(state, entry)}`,
      selectable: entry.last, selected: selected.has(entry.id), pickLabel: `Run after ${entry.label} ${entry.name}`
    } : null;
  })).filter((node): node is ChainNode => node !== null);
  if (!newName) return existing;
  const parents = [...selected].map((id) => state.entries.find((entry) => entry.id === id)).filter((entry): entry is QueueEntry => !!entry);
  const lane = ownChain ? '__new' : parents[0]?.chain ?? state.chains[0]?.id ?? '__new';
  const order = Math.max(0, ...existing.map((node) => node.order + 1));
  return [...existing, {
    id: '__new-prompt', lane, order, label: `new ${newName}`, state: 'queued',
    summary: ownChain ? 'its own chain' : selected.size > 1 ? 'new session · given every answer' : selected.size === 1 ? 'continues that chain' : 'pick a last step',
    selectable: false
  }];
}

export function graphEdges(state: QueueState, selected: Set<string>, connectPrompt: boolean): ChainEdge[] {
  const existing = state.entries.flatMap((entry) => (entry.after ?? []).map((parent) => ({
    id: `${parent}-${entry.id}`, source: parent, target: entry.id,
    state: (entry.after?.length ?? 0) > 1 ? 'dependency' as const : 'queued' as const
  })));
  if (!connectPrompt) return existing;
  return [...existing, ...[...selected].map((parent) => ({
    id: `${parent}-__new-prompt`, source: parent, target: '__new-prompt', state: 'dependency' as const
  }))];
}

function nextLabel(state: QueueState, entry: QueueEntry) {
  return state.entries.find((candidate) => candidate.after?.includes(entry.id))?.label ?? 'the next step';
}
