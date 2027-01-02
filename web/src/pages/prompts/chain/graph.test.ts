import { describe, expect, it } from 'vitest';
import { layoutChainGraph } from '../../../lib/flow/layout';
import { share, team } from '../../settings/source-test-data';
import { chainGraph, shownRuns } from './graph';
import { chainOf, closed, entry, finished, now, open, run, schedule, step, working } from './test-data';

const graphOf = (input: Partial<Parameters<typeof chainGraph>[0]>) => chainGraph({ runs: [], queue: null, schedules: [], sources: [], next: open, now, ...input });
const told = (view: ReturnType<typeof chainGraph>) => view.nodes.map((node) => [node.label, node.standing, node.order]);

describe('the queue as one graph', () => {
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
      ['1a-old.md', 'Done Fri 25 Dec 00:40 UTC', 0],
      ['1a-plan.md', 'Done 00:12 UTC', 1], ['2a-build.md', 'Running since 00:14 UTC', 2], ['3a-tests.md', 'After 2a-build.md', 3],
      ['4a prompt-4.md', 'Next', 4], ['5a prompt-5.md', 'After 4a prompt-4.md', 5],
      ['Every day', 'Sun 27 Dec 06:00 UTC', 6], ['Every week', 'Mon 28 Dec 06:00 UTC', 7]
    ]);
    expect(view.lanes.map(({ label, summary }) => [label, summary])).toEqual([
      ['Finished', '2026-12-25_0000 · 1 of 1 step finished'], ['Running', '2026-12-26_0000 · 1 of 3 steps finished'],
      ['Ahead', '2 prompts'], ['Schedules', '2 prompts']
    ]);
    expect(view.edges.filter((edge) => edge.target === first.id)).toEqual([]);
    expect(view.edges.filter((edge) => edge.target === `${working.id}/1a-plan.md`)).toEqual([]);
    expect(view.edges.filter((edge) => edge.target === second.id).map((edge) => edge.source)).toEqual([first.id]);
    // The view takes in what finished just before, what runs, and the two columns after it.
    expect(view.focus).toEqual(['2026-12-26_0000/1a-plan.md', '2026-12-26_0000/2a-build.md', '2026-12-26_0000/3a-tests.md', first.id]);
    expect(view.anchor).toBe('run:2026-12-26_0000');
  });

  it('draws the real link from a step of a run to the prompt that waits for it, in place of the general line', () => {
    const link = { run: working.id, step: '2a-build.md' };
    const waits = entry(3, { chain: 'a', label: '3a', after_steps: [link], when: { code: 'after', after: ['2a-build.md'] } });
    const free = entry(1, { chain: 'b', label: '1b' });
    const view = graphOf({ runs: [working], queue: chainOf([waits, free]) });

    expect(view.edges.filter((edge) => edge.target === waits.id).map(({ source, state }) => [source, state])).toEqual([[`${working.id}/2a-build.md`, 'queued']]);
    expect(view.edges.some((edge) => edge.id.includes('>'))).toBe(false);
    expect(view.nodes.find((node) => node.id === waits.id)?.standing).toBe('After 2a-build.md');
  });

  it.each([
    ['runs after it when it does not need its success', { requires_success: false }, 'Next'],
    ['still stands behind it when it needs its success', { requires_success: true }, 'After 1a-plan.md'],
    ['still stands behind it in a run from before the setting', {}, 'After 1a-plan.md']
  ])('a step behind a failed step %s', (_, more, standing) => {
    const broken = run('2026-12-26_0000', [step('1a-plan.md', 'failed'), step('2a-build.md', 'queued', more)]);
    expect(graphOf({ runs: [broken] }).nodes.find((node) => node.label === '2a-build.md')?.standing).toBe(standing);
  });

  it('marks the edge of a prompt that requires success, and says on the prompt that the setting can be changed', () => {
    const first = entry(1, { last: false });
    const plain = entry(2, { after: [first.id], last: false });
    const strict = entry(3, { after: [plain.id], requires_success: true });
    const view = graphOf({ queue: chainOf([first, plain, strict]) });

    expect(view.edges.map(({ target, requires }) => [target, requires])).toEqual([[plain.id, undefined], [strict.id, true]]);
    expect(view.nodes.map(({ canToggle, requiresSuccess }) => [canToggle, requiresSuccess])).toEqual([[undefined, undefined], [true, false], [true, true]]);
  });

  it('labels the edge into a prompt that a failed step holds with the reason', () => {
    const failed = run('2026-12-26_0000', [step('1a-plan.md', 'failed')]);
    const link = { run: failed.id, step: '1a-plan.md' };
    const held = (reason: string) => entry(2, { after_steps: [link], requires_success: true, when: { code: 'blocked', issue: '1a-plan failed', reason, step: link, retry: true } });
    const edge = (reason: string) => graphOf({ runs: [failed], queue: chainOf([held(reason)]) }).edges.find((item) => item.target === held(reason).id);

    expect(edge('parent_failed')).toMatchObject({ state: 'blocked', requires: true, reason: 'Skipped: the previous step failed', label: 'Skipped: the previous step failed' });
    expect(edge('parent_canceled')?.label).toBe('Skipped: the previous step was canceled');
    expect(edge('parent_skipped')?.label).toBe('Skipped: the previous step was skipped');
    // A step that did not start or is gone has no such sentence: the prompt says what is wrong where it stands.
    expect(edge('parent_gone')).toMatchObject({ state: 'queued', requires: true });
    expect(edge('parent_gone')?.label).toBeUndefined();
  });

  it('draws what a step waited for in the run before, and no line to a run that is not shown', () => {
    const later = run('2026-12-26_0016', [step('1a-later.md', 'queued', { after_steps: [{ run: working.id, step: '3a-tests.md' }, { run: '2026-12-01_0000', step: 'old.md' }] })]);
    const view = graphOf({ runs: [later, working] });

    expect(view.edges.filter((edge) => edge.target === `${later.id}/1a-later.md`).map(({ source, state }) => [source, state])).toEqual([[`${working.id}/3a-tests.md`, 'dependency']]);
    expect(view.edges.some((edge) => edge.id.includes('>'))).toBe(false);
  });

  it('shows where a prompt came from only where that tells something: History, a run it went on from, one source of several', () => {
    const chips = (more: Parameters<typeof entry>[1], sources = [share, team]) => graphOf({ queue: chainOf([entry(1, more)]), sources }).nodes[0].chip;
    expect(chips({ from: 'upload' })).toBeUndefined();
    expect(chips({ from: 'source', source: '' }, [])).toBeUndefined();
    expect([chips({ from: 'source', source: '' }), chips({ from: 'source', source: 'team' })]).toEqual(['Inbox', 'Team']);
    expect(chips({ from: 'history', rerun_of: { run: '2026-12-20_0000', step: 'old.md' } }, [])).toBe('Rerun · 2026-12-20_0000/old.md');
    expect(chips({ from: 'run', went_on: { run: working.id, step: '3a-tests.md' } }, [])).toBe('Went on');
  });

  it('keeps the steps of a run and the prompts ahead openable, each in its own way', () => {
    const view = graphOf({ runs: [working], queue: chainOf([entry(4)]), schedules: [schedule('day', '2026-12-27T06:00:00Z')] });
    expect(view.nodes.map((node) => [node.href, node.opens])).toEqual([
      ['#step/2026-12-26_0000/1a-plan.md', undefined], ['#step/2026-12-26_0000/2a-build.md', undefined], ['#step/2026-12-26_0000/3a-tests.md', undefined],
      [undefined, true], ['#schedules/day', undefined]
    ]);
  });

  it.each([
    ['the hours are closed', closed, { code: 'hours', at: closed.at } as const, 'Sun 27 Dec 00:00 UTC', 'queued'],
    ['a prompt cannot run', open, { code: 'blocked', issue: 'The prompt is empty' } as const, 'Cannot run: The prompt is empty', 'failed'],
    ['its start failed', open, { code: 'retry', at: '2026-12-26T00:25:00Z' } as const, 'Tries again 00:25 UTC', 'queued']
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

  it('stands the steps behind a split one column right of it, and the join right of both', () => {
    const plan = entry(1, { last: false });
    const build = entry(2, { after: [plan.id], last: false });
    const docs = entry(3, { chain: 'b', label: '2b', after: [plan.id], requires_success: true, last: false });
    const check = entry(4, { chain: 'b', label: '3b', after: [docs.id], last: false });
    const join = entry(5, { after: [build.id, check.id], requires_success: true });
    const view = graphOf({ queue: chainOf([plan, build, docs, check, join]) });
    expect(new Map(view.nodes.map(({ id, order, row }) => [id, [order, row]]))).toEqual(new Map([
      [plan.id, [0, 0]], [build.id, [1, 0]], [join.id, [3, 0]], [docs.id, [1, 1]], [check.id, [2, 1]]
    ]));
    expect(view.edges.map(({ source, target, requires }) => [source, target, !!requires])).toEqual([
      [plan.id, build.id, false], [plan.id, docs.id, true], [docs.id, check.id, false], [build.id, join.id, true], [check.id, join.id, true]
    ]);
  });

  it('says that a ready step of a run waits for a free lane, and keeps the other words for the other waits', () => {
    const split = (more = {}) => run('2026-12-26_0000', [
      step('1a-plan.md', 'done', { finished: '2026-12-26T00:12:00Z' }), step('2a-build.md', 'running', { started: '2026-12-26T00:14:00Z', after: ['1a-plan.md'] } as object),
      step('2b-docs.md', 'queued', { after: ['1a-plan.md'], waits_for: 'lane' } as object), step('3b-check.md', 'queued', { after: ['2b-docs.md'] } as object)
    ], more);
    const stands = (shown: ReturnType<typeof split>) => graphOf({ runs: [shown] }).nodes.slice(2).map(({ standing, state }) => [standing, state]);
    expect(stands(split())).toEqual([['Waiting for a free lane', 'queued'], ['After 2b-docs.md', 'queued']]);
    expect(stands(split({ paused: true }))[0]).toEqual(['Paused', 'queued']);
  });

  it('says which step a ready step of a run waits for in its project', () => {
    const behind = { run: '2026-12-26_0000', step: '1a-plan.md', label: '1a', project: 'Web shop' };
    const shown = run('2026-12-26_0000', [
      step('1a-plan.md', 'done', { finished: '2026-12-26T00:12:00Z' }), step('2b-docs.md', 'queued', { after: ['1a-plan.md'], waits_for: 'project', behind } as object)
    ]);
    expect(graphOf({ runs: [shown] }).nodes[1]).toMatchObject({
      standing: 'Waits for 1a in Web shop', help: 'Waits for 1a in Web shop. Another prompt works in the same folder. One prompt at a time works there (Settings, Projects).'
    });
  });
});
