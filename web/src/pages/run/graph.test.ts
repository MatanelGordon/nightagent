import { describe, expect, it } from 'vitest';
import type { Run } from '../../lib/timeline/run-data';
import { graphForRun } from './graph';

const step = (name: string, status: string, more: Record<string, unknown> = {}) => ({ name, status, attempts: 1, chain: 'b', events: [], ...more });

describe('the links of a step in the run graph', () => {
  const run = {
    id: 'night', started: '2026-12-21T22:39:00Z', steps: [
      step('1-done.md', 'done', { report: 'ready', started: '2026-12-21T22:39:00Z' }),
      step('2-failed.md', 'failed', { started: '2026-12-21T22:40:00Z' }),
      step('3-ahead.md', 'not_started', { attempts: 0 })
    ]
  } as unknown as Run;
  const nodes = () => graphForRun(run).nodes;

  it('gives a done step its answer, report and output log', () => {
    expect(nodes()[0]).toMatchObject({ href: '#step/night/1-done.md', answerHref: '#step/night/1-done.md/answer', reportHref: '#run/night/1-done.md/report', logHref: '#step/night/1-done.md/log' });
  });

  it('gives a failed step its output log only, and a step that has not run nothing', () => {
    const [, failed, ahead] = nodes();
    expect(failed).toMatchObject({ answerHref: undefined, reportHref: undefined, logHref: '#step/night/2-failed.md/log' });
    expect(ahead).toMatchObject({ answerHref: undefined, reportHref: undefined, logHref: undefined });
  });

  it('says why a chain stopped', () => {
    expect(graphForRun(run).lanes[0].summary).toBe('stopped after 2-failed.md failed');
  });

  const summary = (...steps: ReturnType<typeof step>[]) => graphForRun({ id: 'night', steps } as unknown as Run).lanes[0].summary;

  it.each([
    ['a later step was skipped', [step('1-failed.md', 'failed'), step('2-skipped.md', 'skipped', { attempts: 0, requires_success: true })], 'stopped after 1-failed.md failed'],
    ['the failed step is the last one', [step('1-done.md', 'done'), step('2-failed.md', 'failed')], 'stopped after 2-failed.md failed'],
    ['one step was skipped and another ran on', [step('1-failed.md', 'failed'), step('2-skipped.md', 'skipped', { attempts: 0, requires_success: true }), step('3-done.md', 'done', { requires_success: false })], 'stopped after 1-failed.md failed']
  ])('says that a chain stopped when %s', (_, steps, text) => {
    expect(summary(...steps)).toBe(text);
  });

  it.each([
    ['the next step ran after the failure', [step('1-failed.md', 'failed'), step('2-done.md', 'done', { requires_success: false })], '1 of 2 done'],
    ['the next step runs now', [step('1-done.md', 'done'), step('2-failed.md', 'failed'), step('3-running.md', 'running', { requires_success: false })], '1 of 3 done'],
    ['the next step is still to run', [step('1-failed.md', 'failed'), step('2-queued.md', 'queued', { attempts: 0, requires_success: false })], '0 of 2 done'],
    ['nothing failed', [step('1-done.md', 'done'), step('2-done.md', 'done')], '2 of 2 done']
  ])('counts the steps of a chain when %s', (_, steps, text) => {
    expect(summary(...steps)).toBe(text);
  });

  it('says that a ready step waits for a free lane, as a step that is ahead and not as a blocked one', () => {
    const split = { id: 'night', steps: [
      step('1a-plan.md', 'done', { chain: 'a' }), step('2a-build.md', 'running', { chain: 'a', after: ['1a-plan.md'] }),
      step('2b-docs.md', 'queued', { attempts: 0, after: ['1a-plan.md'], waits_for: 'lane', requires_success: false })
    ] } as unknown as Run;
    const { nodes, edges } = graphForRun(split);
    expect(nodes.map(({ standing, state, order }) => [standing, state, order])).toEqual([[undefined, 'done', 0], [undefined, 'running', 1], ['Waiting for a free lane', 'queued', 1]]);
    expect(edges.map(({ state }) => state)).not.toContain('blocked');
  });

  it('says which step a ready step waits for in its project', () => {
    const behind = { run: 'night', step: '2a-build.md', label: '2a', project: 'Web shop' };
    const shown = { id: 'night', steps: [
      step('2a-build.md', 'running', { chain: 'a' }), step('2b-docs.md', 'queued', { chain: 'b', attempts: 0, waits_for: 'project', behind, requires_success: false })
    ] } as unknown as Run;
    expect(graphForRun(shown).nodes.map(({ standing, help }) => [standing, help])).toEqual([
      [undefined, undefined], ['Waits for 2a in Web shop', 'Waits for 2a in Web shop. Another prompt works in the same folder. One prompt at a time works there (Settings, Projects).']
    ]);
  });
});
