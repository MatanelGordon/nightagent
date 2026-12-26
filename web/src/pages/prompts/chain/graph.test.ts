import { describe, expect, it } from 'vitest';
import { layoutChainGraph } from '../../../lib/flow/layout';
import { chainGraph, shownRuns } from './graph';
import { chainOf, closed, entry, finished, now, open, run, schedule, step, working } from './test-data';

const graphOf = (input: Partial<Parameters<typeof chainGraph>[0]>) => chainGraph({ runs: [], queue: null, schedules: [], sources: [], next: open, now, ...input });
const told = (view: ReturnType<typeof chainGraph>) => view.nodes.map((node) => [node.label, node.standing, node.order]);

describe('the chain as one graph', () => {
  it('shows the run that finished last and every unfinished run, the oldest first', () => {
    const waiting = run('2026-12-26_0016', [step('1a-later.md', 'queued')]);
    const older = { ...finished, id: '2026-12-24_0000' };
    expect(shownRuns([waiting, working, finished, older]).map(({ id }) => id)).toEqual([finished.id, working.id, waiting.id]);
    expect(shownRuns([])).toEqual([]);
  });

  it("tells the owner's night from left to right: done, running, behind it, next, and then by its time", () => {
    const first = entry(4, { when: { code: 'next', behind: working.id } });
    const second = entry(5, { after: [first.id], when: { code: 'after', after: ['4a prompt-4.md'] } });
    const view = graphOf({
      runs: [working, finished], queue: chainOf([first, second]),
      schedules: [schedule('week', '2026-12-28T06:00:00Z'), schedule('day', '2026-12-27T06:00:00Z'), schedule('off', null, { enabled: false })]
    });

    expect(told(view)).toEqual([
      ['1a-old.md', 'Done Fri 25 Dec 00:40', 0],
      ['1a-plan.md', 'Done 00:12', 1], ['2a-build.md', 'Running since 00:14', 2], ['3a-tests.md', 'After 2a-build.md', 3],
      ['4a prompt-4.md', 'Next', 4], ['5a prompt-5.md', 'After 4a prompt-4.md', 5],
      ['Every day', 'Sun 27 Dec 06:00', 6], ['Every week', 'Mon 28 Dec 06:00', 7]
    ]);
    expect(view.lanes.map(({ label, summary }) => [label, summary])).toEqual([
      ['Finished', '2026-12-25_0000 · 1 of 1 step finished'], ['Running', '2026-12-26_0000 · 1 of 3 steps finished'],
      ['Ahead', '2 prompts'], ['Recurring', '2 prompts']
    ]);
    // One line leads from each part to the next; a recurring prompt runs at its own time.
    const joins = view.edges.filter((edge) => edge.id.includes('>')).map(({ source, target }) => [source, target]);
    expect(joins).toEqual([
      ['2026-12-25_0000/1a-old.md', '2026-12-26_0000/1a-plan.md'], ['2026-12-26_0000/3a-tests.md', first.id]
    ]);
    // The view takes in what finished just before, what runs, and the two columns after it.
    expect(view.focus).toEqual(['2026-12-26_0000/1a-plan.md', '2026-12-26_0000/2a-build.md', '2026-12-26_0000/3a-tests.md', first.id]);
    expect(view.anchor).toBe('run:2026-12-26_0000');
  });

  it('keeps the steps of a run and the prompts ahead openable, each in its own way', () => {
    const view = graphOf({ runs: [working], queue: chainOf([entry(4)]), schedules: [schedule('day', '2026-12-27T06:00:00Z')] });
    expect(view.nodes.map((node) => [node.href, node.opens])).toEqual([
      ['#step/2026-12-26_0000/1a-plan.md', undefined], ['#step/2026-12-26_0000/2a-build.md', undefined], ['#step/2026-12-26_0000/3a-tests.md', undefined],
      [undefined, true], ['#schedules/day', undefined]
    ]);
  });

  it.each([
    ['the hours are closed', closed, { code: 'hours', at: closed.at } as const, 'Sun 27 Dec 00:00', 'queued'],
    ['a prompt cannot run', open, { code: 'blocked', issue: 'The prompt is empty' } as const, 'Cannot run: The prompt is empty', 'failed'],
    ['its start failed', open, { code: 'retry', at: '2026-12-26T00:25:00Z' } as const, 'Tries again 00:25', 'queued']
  ])('says what a prompt ahead waits for when %s', (_name, next, when, standing, state) => {
    const view = graphOf({ queue: chainOf([entry(1, { when })]), next });
    expect(view.nodes.map((node) => [node.standing, node.state])).toEqual([[standing, state]]);
    expect(view).toMatchObject({ focus: [entry(1).id], anchor: 'ahead' });
  });

  it('says that a paused run waits, and looks at its next steps', () => {
    const paused = run('2026-12-26_0000', [step('1a-plan.md', 'done', { finished: '2026-12-26T00:12:00Z' }), step('2a-build.md', 'queued')], { paused: true });
    const view = graphOf({ runs: [paused] });
    expect(view.lanes[0].label).toBe('Paused');
    expect(told(view)[1]).toEqual(['2a-build.md', 'Paused', 1]);
    expect(view.focus).toEqual(['2026-12-26_0000/1a-plan.md', '2026-12-26_0000/2a-build.md']);
  });

  it('looks at the end of what there is when nothing runs and nothing is ahead', () => {
    expect(graphOf({ runs: [finished], schedules: [schedule('day', '2026-12-27T06:00:00Z')] }))
      .toMatchObject({ focus: ['2026-12-25_0000/1a-old.md', 'schedule:day'], anchor: 'run:2026-12-25_0000' });
    expect(graphOf({})).toEqual({ nodes: [], edges: [], lanes: [], focus: [], anchor: '' });
  });

  it.each([1, 12, 60])('stays one flow with %i prompts, side by side or in a line, and takes in no more than it can show', (count) => {
    const beside = Array.from({ length: count }, (_, index) => entry(index + 1, { chain: String.fromCharCode(97 + index % 26) + (index >= 26 ? Math.floor(index / 26) : '') }));
    const inLine = Array.from({ length: count }, (_, index) => entry(index + 1, { after: index ? [entry(index).id] : [] }));
    for (const entries of [beside, inLine]) {
      const view = graphOf({ runs: [working], queue: chainOf(entries) });
      const layout = layoutChainGraph(view.nodes, view.lanes, view.edges);
      const places = new Set(layout.nodes.map(({ position }) => `${position.x}:${position.y}`));
      expect(places.size).toBe(view.nodes.length);
      // Beside the run at work: the first prompts ahead, four lines of them at most.
      expect(view.focus.slice(0, 3)).toEqual(['2026-12-26_0000/1a-plan.md', '2026-12-26_0000/2a-build.md', '2026-12-26_0000/3a-tests.md']);
      expect(view.focus.slice(3)).toEqual(entries.slice(0, entries === beside ? 4 : 1).map(({ id }) => id));
      // With nothing at work: the first three columns, four lines of them at most.
      const idle = graphOf({ queue: chainOf(entries) });
      expect(idle.focus).toEqual(entries.slice(0, entries === beside ? 4 : 3).map(({ id }) => id));
    }
  });

  it('keeps the same steps in view from one reading to the next', () => {
    const queue = chainOf([entry(4)]);
    const first = graphOf({ runs: [working], queue });
    const again = graphOf({ runs: [structuredClone(working)], queue: structuredClone(queue), now: now + 6000 });
    expect(again).toEqual(first);
  });
});
