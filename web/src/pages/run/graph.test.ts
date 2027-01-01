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
});
