import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { stepKey, type QueueState } from '../../../lib/queue';
import type { NextRun } from '../../../lib/runs/hours';
import { now } from '../chain/test-data';
import { canWait, graphEdges, graphLanes, graphNodes, pickable } from './graph';
import { empty, noTail, queued, tail } from './test-fixtures';

const open: NextRun = { read: true, at: '2026-12-27T00:00:00Z', timezone: 'UTC', hours: { open: true, closes: '2026-12-26T07:30:00Z' } };
const zero = '0001-01-01T00:00:00Z';
const building = { run: '2026-12-26_0000', step: '2a-build.md', chain: 'a', number: 2, status: 'running', started: '2026-12-26T00:14:00Z', next: zero };
const waitingStep = { run: '2026-12-26_0016', step: '1b-notes.md', chain: 'b', number: 1, status: 'queued', started: zero, next: zero };
const ahead = { ...tail, chain: 'c', label: '1c', when: { code: 'next' as const, behind: building.run } };
const state: QueueState = { ...queued, chains: [{ id: 'c', entries: [ahead.id] }], entries: [ahead], steps: [building, waitingStep] };
const told = (nodes: ReturnType<typeof graphNodes>) => nodes.map((node) => [node.label, node.standing, node.order, node.selectable]);

// A time of the same day is said without its day, so the date stands still in the night of the steps.
beforeEach(() => { vi.useFakeTimers({ toFake: ['Date'], now }); });
afterEach(() => { vi.useRealTimers(); });

describe('what a new prompt can wait for, as a graph', () => {
  it('shows the steps of unfinished runs with where they stand, left of the prompts of the chain', () => {
    expect(told(graphNodes(state, new Set(), false, '', open))).toEqual([
      ['2a-build.md', 'Running since 00:14 UTC', 0, true], ['1b-notes.md', 'Waits in its run', 0, true], ['1c first.md', 'Next', 1, true]
    ]);
    expect(graphLanes(state, false).map(({ label, summary }) => [label, summary])).toEqual([
      ['Chain a', 'run 2026-12-26_0000'], ['Chain b', 'run 2026-12-26_0016'], ['Chain c', '1 step']
    ]);
    // The run is named once, on the lane: a step that can be picked has room for its name and one line.
    expect(graphNodes(state, new Set(), false, '', open).slice(0, 2).map((node) => node.summary)).toEqual([undefined, undefined]);
  });

  it('says where a prompt of the chain stands instead of repeating that it can be picked', () => {
    const [node] = graphNodes({ ...queued, entries: [{ ...tail, when: { code: 'hours', at: open.at } }] }, new Set(), false, '', open);
    expect([node.standing, node.summary]).toEqual(['Sun 27 Dec 00:00 UTC', 'First prompt']);
  });

  it('puts the new prompt behind what it waits for, without a Pick button of its own', () => {
    const picked = new Set([stepKey(building), ahead.id]);
    const added = graphNodes(state, picked, false, 'new.md', open).at(-1)!;

    expect(added).toMatchObject({ label: 'new new.md', lane: 'step:2026-12-26_0000/2a-build.md', order: 2, summary: 'new session · given every answer' });
    expect('selectable' in added).toBe(false);
    expect(graphEdges(state, picked, true).map(({ source, target }) => [source, target])).toEqual([
      ['2026-12-26_0000/2a-build.md', added.id], [ahead.id, added.id]
    ]);
  });

  it('knows what can be picked: the last step of each chain and every step that the service lists', () => {
    expect([...pickable(state)]).toEqual(['2026-12-26_0000/2a-build.md', '2026-12-26_0016/1b-notes.md', ahead.id]);
    expect([canWait(state), canWait(queued), canWait(noTail), canWait(empty), canWait({ ...empty, steps: [building] })]).toEqual([true, true, false, false, true]);
  });
});
