import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { stepKey, type QueueState } from '../../../lib/queue';
import type { NextRun } from '../../../lib/runs/hours';
import { now } from '../chain/test-data';
import { canWait, graphEdges, graphLanes, graphNodes, lineGoesOn, pickable, splitHints } from './graph';
import { empty, noTail, queued, tail } from './test-fixtures';

const open: NextRun = { read: true, at: '2026-12-27T00:00:00Z', timezone: 'UTC', hours: { open: true, closes: '2026-12-26T07:30:00Z' } };
const zero = '0001-01-01T00:00:00Z';
const building = { run: '2026-12-26_0000', step: '2a-build.md', chain: 'a', number: 2, status: 'running', started: '2026-12-26T00:14:00Z', next: zero, requires_success: false };
const waitingStep = { run: '2026-12-26_0016', step: '1b-notes.md', chain: 'b', number: 1, status: 'queued', started: zero, next: zero, requires_success: false };
const ahead = { ...tail, chain: 'c', label: '1c', when: { code: 'next' as const, behind: building.run } };
const state: QueueState = { ...queued, chains: [{ id: 'c', entries: [ahead.id] }], entries: [ahead], steps: [building, waitingStep] };
const plan = { ...tail, name: 'plan.md', last: false };
const build = { ...tail, id: '2222222222222222', name: 'build.md', label: '2a', after: [plan.id] };
const docs = { ...tail, id: '3333333333333333', name: 'docs.md', chain: 'b', label: '2b', after: [plan.id] };
const split: QueueState = { ...queued, entries: [plan, build, docs], chains: [{ id: 'a', entries: [plan.id, build.id] }, { id: 'b', entries: [docs.id] }] };
const night = building.run;
const step = (name: string, chain: string, number: number, more = {}) => ({ run: night, step: name, chain, number, status: 'queued', started: zero, next: zero, requires_success: false, ...more });
const told = (nodes: ReturnType<typeof graphNodes>) => nodes.map((node) => [node.label, node.standing, node.order, node.selectable]);

// A time of the same day is said without its day, so the date stands still in the night of the steps.
beforeEach(() => { vi.useFakeTimers({ toFake: ['Date'], now }); });
afterEach(() => { vi.useRealTimers(); });

describe('what a new prompt can wait for, as a graph', () => {
  it('shows the steps of unfinished runs with where they stand, left of the prompts of the queue', () => {
    expect(told(graphNodes(state, new Set(), false, '', open))).toEqual([
      ['2a-build.md', 'Running since 00:14 UTC', 0, true], ['1b-notes.md', 'Waits in its run', 0, true], ['1c first.md', 'Next', 1, true]
    ]);
    expect(graphLanes(state, false).map(({ label, summary }) => [label, summary])).toEqual([
      ['Chain a', 'run 2026-12-26_0000'], ['Chain b', 'run 2026-12-26_0016'], ['Chain c', '1 step']
    ]);
    // The run is named once, on the lane: a step that can be picked has room for its name and one line.
    expect(graphNodes(state, new Set(), false, '', open).slice(0, 2).map((node) => node.summary)).toEqual([undefined, undefined]);
  });

  it('says where a prompt of the queue stands instead of repeating that it can be picked', () => {
    const [node] = graphNodes({ ...queued, entries: [{ ...tail, when: { code: 'hours', at: open.at } }] }, new Set(), false, '', open);
    expect([node.standing, node.summary]).toEqual(['Sun 27 Dec 00:00 UTC', 'First prompt']);
  });

  it('puts the new prompt behind what it waits for, without a Pick button of its own', () => {
    const picked = new Set([stepKey(building), ahead.id]);
    const added = graphNodes(state, picked, false, 'new.md', open).at(-1)!;

    expect(added).toMatchObject({ label: 'new new.md', lane: 'c', order: 2, summary: 'new session · given every answer' });
    expect('selectable' in added).toBe(false);
    expect(graphEdges(state, picked, true).map(({ source, target }) => [source, target])).toEqual([
      ['2026-12-26_0000/2a-build.md', added.id], [ahead.id, added.id]
    ]);
  });

  it('knows what can be picked: every prompt of the queue, followed or not, and every step that the service lists', () => {
    expect([...pickable(state)]).toEqual(['2026-12-26_0000/2a-build.md', '2026-12-26_0016/1b-notes.md', ahead.id]);
    expect([...pickable(split)]).toEqual([plan.id, build.id, docs.id]);
    expect([canWait(state), canWait(queued), canWait(noTail), canWait(empty), canWait({ ...empty, steps: [building] })]).toEqual([true, true, true, false, true]);
  });

  it('lays out a split by depth and lets its first step be picked too', () => {
    const nodes = graphNodes(split, new Set([plan.id]), true, 'new.md', open);
    expect(nodes.map(({ label, lane, order, selectable }) => [label, lane, order, selectable])).toEqual([
      ['1a plan.md', 'a', 0, true], ['2a build.md', 'a', 1, true], ['2b docs.md', 'b', 1, true], ['new new.md', '__new', 1, undefined]
    ]);
    expect(nodes[0].summary).toBe('runs before 2a and 2b');
    expect(graphEdges(split, new Set([plan.id]), true).map(({ source, target }) => [source, target])).toEqual([[plan.id, build.id], [plan.id, docs.id], [plan.id, '__new-prompt']]);
  });

  it('puts the steps of a run on one line for each of its chains, with the arrows between them and to the queue', () => {
    const after = { ...tail, id: '5555555555555555', name: 'later.md', after_steps: [{ run: night, step: '3a-tests.md' }], requires_success: true };
    const working: QueueState = {
      ...queued, entries: [after], chains: [{ id: 'a', entries: [after.id] }],
      steps: [
        step('2a-build.md', 'a', 2, { status: 'running', followed_by: ['3a-tests.md', '3b-docs.md'] }),
        step('3a-tests.md', 'a', 3, { after: ['2a-build.md'], followed_by: ['later.md'] }), step('3b-docs.md', 'b', 3, { after: ['2a-build.md'], waits_for: 'lane' as const })
      ]
    };
    const nodes = graphNodes(working, new Set(), false, '', open);
    expect(nodes.map(({ label, order, standing }) => [label, order, standing])).toEqual([
      ['2a-build.md', 0, 'Running'], ['3a-tests.md', 1, 'Waits in its run'], ['3b-docs.md', 1, 'Waiting for a free lane'], ['1a later.md', 2, '']
    ].map(([label, order, standing]) => [label, order, standing === 'Running' ? nodes[0].standing : standing]));
    expect(nodes[0].lane).toBe(nodes[1].lane);
    expect(nodes[0].lane).not.toBe(nodes[2].lane);
    expect(graphLanes(working, false).map(({ label, summary }) => [label, summary])).toEqual([['Chain a', `run ${night}`], ['Chain b', `run ${night}`], ['Chain a', '1 step']]);
    expect(graphEdges(working, new Set(), false).map(({ source, target, requires }) => [source, target, !!requires])).toEqual([
      [`${night}/2a-build.md`, `${night}/3a-tests.md`, false], [`${night}/2a-build.md`, `${night}/3b-docs.md`, false], [`${night}/3a-tests.md`, after.id, true]
    ]);
  });

  it('says which step a step of a run waits for in its project', () => {
    const behind = { run: night, step: '2a-build.md', label: '2a', project: 'Web shop' };
    const working: QueueState = { ...queued, steps: [step('3b-docs.md', 'b', 3, { waits_for: 'project' as const, behind })] };
    expect(graphNodes(working, new Set(), false, '', open)[0]).toMatchObject({
      standing: 'Waits for 2a in Web shop', help: 'Waits for 2a in Web shop. Another prompt works in the same folder. One prompt at a time works there (Settings, Projects).'
    });
  });

  it('draws no arrow between two steps of a run because a prompt of the queue has the file name of one', () => {
    // a.md and tests.md of the run wait for nothing. Another tests.md, in the queue, waits for a.md.
    const other = { ...tail, id: '6666666666666666', name: 'tests.md', after_steps: [{ run: night, step: 'a.md' }] };
    const working: QueueState = {
      ...queued, entries: [other], chains: [{ id: 'a', entries: [other.id] }],
      steps: [step('a.md', 'a', 1, { followed_by: ['tests.md'] }), step('tests.md', 'b', 1)]
    };
    expect(graphEdges(working, new Set(), false).map(({ source, target }) => [source, target])).toEqual([[`${night}/a.md`, other.id]]);
    expect(graphNodes(working, new Set(), false, '', open).map(({ label, order }) => [label, order])).toEqual([['a.md', 0], ['tests.md', 0], ['1a tests.md', 1]]);
  });

  it('draws the special arrow to every step of a run that must succeed, on each of its arrows, and the plain one beside it', () => {
    const working: QueueState = {
      ...empty,
      steps: [
        step('a.md', 'a', 1, { followed_by: ['b.md', 'c.md'] }), step('b.md', 'a', 2, { after: ['a.md'], requires_success: true, followed_by: ['join.md'] }),
        step('c.md', 'b', 2, { after: ['a.md'], followed_by: ['join.md'] }), step('join.md', 'a', 3, { after: ['b.md', 'c.md'], requires_success: true })
      ]
    };
    expect(graphEdges(working, new Set(), false).map(({ id, requires }) => [id.replaceAll(`${night}/`, ''), !!requires])).toEqual([
      ['a.md-b.md', true], ['a.md-c.md', false], ['b.md-join.md', true], ['c.md-join.md', true]
    ]);
  });

  it('knows whose line a new prompt carries on: the first pick that ends its own, or none', () => {
    expect(lineGoesOn(split, new Set([plan.id]))).toBe('');
    expect(lineGoesOn(split, new Set([plan.id, docs.id, build.id]))).toBe(build.id);
    expect(lineGoesOn(state, new Set([stepKey(building)]))).toBe(stepKey(building));
    expect(lineGoesOn({ ...state, steps: [{ ...building, line_goes_on: true }] }, new Set([stepKey(building)]))).toBe('');
  });

  it('carries on behind steps of runs as NightAgent says: the first pick without line_goes_on, followed or not', () => {
    // The join goes on with chain a, so chain b is free although the join waits for its step too.
    const a = step('a.md', 'a', 1, { followed_by: ['join.md'], line_goes_on: true });
    const b = step('b.md', 'b', 1, { followed_by: ['join.md'] });
    const c = step('c.md', 'c', 1);
    const working: QueueState = { ...empty, steps: [a, b, c, step('join.md', 'a', 2, { after: ['a.md', 'b.md'] })] };
    const lineOf = (...picks: typeof a[]) => lineGoesOn(working, new Set(picks.map(stepKey)));
    expect([lineOf(a), lineOf(b), lineOf(a, b), lineOf(c, b, a), lineOf(a, c)]).toEqual(['', stepKey(b), stepKey(b), stepKey(b), stepKey(c)]);
    expect(graphNodes(working, new Set([stepKey(b)]), false, 'new.md', open).at(-1)!.lane).toBe(`step:${night}/b`);
  });

  it.each([
    ['nothing that is followed', [], [], []],
    ['a prompt with one follower', ['build.md'], [], ['1a plan.md already has a next step: 2a build.md. Both start when it ends, side by side if a lane is free.']],
    ['a prompt with two followers', ['build.md', 'docs.md'], [], ['1a plan.md already has next steps: 2a build.md and 2b docs.md. All start when it ends, side by side while lanes are free.']],
    ['a prompt with many', ['build.md', 'docs.md', 'c.md', 'd.md', 'e.md'], [], ['1a plan.md already has next steps: 2a build.md, 2b docs.md and 3 more. All start when it ends, side by side while lanes are free.']],
    ['a step of a run', [], ['3a-tests.md'], ['2a-build.md already has a next step: 3a-tests.md. This prompt starts in the next run, after run 2026-12-26_0000.']]
  ])('says what a pick means that already has next steps: %s', (_, names, followed_by, hints) => {
    const followers = names.map((name, index) => ({ ...tail, id: `f${index}`, name, chain: 'abcde'[index], label: `2${'abcde'[index]}`, after: [plan.id] }));
    const queue: QueueState = { ...queued, entries: [plan, ...followers], chains: [], steps: [{ ...building, followed_by }] };
    expect(splitHints(queue, new Set([followed_by.length ? stepKey(building) : plan.id]))).toEqual(hints);
  });
  it.each([
    ['one follower', ['build.md'], '1a plan.md already has a next step: 2a build.md. Both start when it ends, side by side if a lane is free and they do not work in the same project.'],
    ['two followers', ['build.md', 'docs.md'], '1a plan.md already has next steps: 2a build.md and 2b docs.md. All start when it ends, side by side while lanes are free, but one after the other in the same project.']
  ])('adds what a project means when the prompt takes turns: %s', (_, names, hint) => {
    const followers = names.map((name, index) => ({ ...tail, id: `f${index}`, name, chain: 'abcde'[index], label: `2${'abcde'[index]}`, after: [plan.id] }));
    const queue: QueueState = { ...queued, entries: [plan, ...followers], chains: [] };
    expect(splitHints(queue, new Set([plan.id]), true)).toEqual([hint]);
    expect(splitHints(queue, new Set([plan.id]), false)).toEqual(splitHints(queue, new Set([plan.id])));
    expect(splitHints(queue, new Set([plan.id]), false)[0]).not.toContain('project');
  });


  it('says of a join behind a followed step that it runs beside the next step, once all it waits for has ended', () => {
    const other = { ...tail, id: '4444444444444444', name: 'other.md', chain: 'c', label: '1c' };
    expect(splitHints({ ...split, entries: [...split.entries, other] }, new Set([plan.id, other.id]))).toEqual([
      '1a plan.md already has next steps: 2a build.md and 2b docs.md. This prompt runs beside them, once everything it waits for has ended.'
    ]);
  });

  it('never says that the new prompt runs beside a step it waits for, picked or behind a pick', () => {
    const beside = '1a plan.md already has a next step: 2a build.md. This prompt runs beside it, once everything it waits for has ended.';
    expect(splitHints(split, new Set([plan.id, docs.id]))).toEqual([beside]);
    expect(splitHints(split, new Set([plan.id, docs.id, build.id]))).toEqual([]);
    // last.md waits for docs.md, so a prompt behind last.md waits for docs.md too.
    const last = { ...tail, id: '4444444444444444', name: 'last.md', chain: 'b', label: '3b', after: [docs.id] };
    expect(splitHints({ ...split, entries: [...split.entries, last] }, new Set([plan.id, last.id]))).toEqual([beside]);
  });

  it('leaves the steps of a run that the new prompt waits for out of the hint, by the step and not by its file name', () => {
    const inRun = [step('a.md', 'a', 1, { followed_by: ['b.md', 'c.md'] }), step('b.md', 'a', 2, { after: ['a.md'], followed_by: ['d.md'] }), step('c.md', 'b', 2, { after: ['a.md'] }), step('d.md', 'a', 3, { after: ['b.md'] })];
    const working: QueueState = { ...empty, steps: inRun };
    const pick = (...names: string[]) => new Set(names.map((name) => `${night}/${name}`));
    const nextRun = (name: string) => `a.md already has a next step: ${name}. This prompt starts in the next run, after run ${night}.`;
    expect(splitHints(working, pick('a.md', 'd.md'))).toEqual([nextRun('c.md')]);
    expect(splitHints({ ...working, steps: inRun.filter((item) => item.step !== 'c.md').map((item) => item.step === 'a.md' ? { ...item, followed_by: ['b.md'] } : item) }, pick('a.md', 'b.md', 'd.md'))).toEqual([]);

    // A prompt of the queue behind a.md is left out once something behind it is picked, and a step of the run with its
    // file name does not stand in for it.
    const queuedB = { ...tail, id: '7777777777777777', name: 'b.md', after_steps: [{ run: night, step: 'a.md' }] };
    const alone: QueueState = { ...queued, entries: [queuedB], steps: [step('a.md', 'a', 1, { followed_by: ['b.md'] }), step('b.md', 'b', 1)] };
    expect(splitHints(alone, pick('a.md', 'b.md'))).toEqual([nextRun('b.md')]);
    expect(splitHints(alone, new Set([`${night}/a.md`, queuedB.id]))).toEqual([]);
  });
});
