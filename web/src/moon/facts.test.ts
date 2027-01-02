import { describe, expect, it } from 'vitest';
import type { Run, RunStep, StatusResponse } from '../lib/timeline/run-data';
import { moonFacts } from './facts';

const step = (status: string, name = 'a.md'): RunStep => ({ name, chain: 'a', slug: name, status, attempts: 0, failures: 0, waits: 0, started: '', finished: '', next: '', events: [] });
const run = (id: string, finished: string, ...statuses: string[]): Run => ({ id, started: '2027-01-01T22:00:00Z', finished, stop: '', cutoff: '', paused: false, steps: statuses.map((status, index) => step(status, `s${index}.md`)) });
const open = '0001-01-01T00:00:00Z';
const status = (over: Partial<StatusResponse> = {}): StatusResponse => ({ runs: [], timezone: 'UTC', healthy: true, ...over });

describe('the facts of the home', () => {
  it('is empty and of unknown state without a status', () => {
    expect(moonFacts(null)).toEqual({ running: 0, ahead: 0, atRisk: false, online: undefined, pages: {} });
  });

  it('counts the steps running and ahead in the runs that are not finished', () => {
    const facts = moonFacts(status({ runs: [run('r1', open, 'running', 'queued', 'queued', 'done', 'running'), run('r0', '2027-01-01T20:00:00Z', 'done', 'queued')] }));
    expect([facts.running, facts.ahead]).toEqual([2, 2]);
    expect(facts.pages.runs).toEqual({ hint: '2 running, 2 ahead', mark: 'live' });
  });

  it('says only what is there and marks a live page only while something runs', () => {
    expect(moonFacts(status({ runs: [run('r1', open, 'queued', 'queued', 'queued')] })).pages.runs).toEqual({ hint: '3 ahead', mark: null });
    expect(moonFacts(status({ runs: [run('r1', open, 'running')] })).pages.runs).toEqual({ hint: '1 running', mark: 'live' });
    expect(moonFacts(status()).pages.runs).toEqual({ hint: 'Nothing running', mark: null });
  });

  it('says that failed steps need you, in the words of the glossary', () => {
    const done = '2027-01-01T23:00:00Z';
    expect(moonFacts(status({ runs: [run('r1', done, 'done', 'failed'), run('r2', done, 'failed', 'failed')] })).pages.history).toEqual({ hint: '3 failed steps need you', mark: 'needs' });
    expect(moonFacts(status({ runs: [run('r1', done, 'failed')] })).pages.history).toEqual({ hint: '1 failed step needs you', mark: 'needs' });
    expect(moonFacts(status({ runs: [run('r1', done, 'done', 'skipped')] })).pages.history).toEqual({ hint: 'Nothing needs you', mark: null });
  });

  it('counts a failed step of the run that is still going', () => {
    expect(moonFacts(status({ runs: [run('r1', open, 'failed', 'running'), run('r2', '2027-01-01T23:00:00Z', 'done')] })).pages.history).toEqual({ hint: '1 failed step needs you', mark: 'needs' });
  });

  it('never says that nothing needs you while the Queue lists a step under Needs attention', () => {
    const done = '2027-01-01T23:00:00Z';
    for (const state of ['waiting_for_budget', 'retrying', 'canceled', 'not_started']) {
      expect(moonFacts(status({ runs: [run('r1', open, 'running', state)] })).pages.history).toEqual({ hint: '1 step needs attention', mark: 'needs' });
    }
    expect(moonFacts(status({ runs: [run('r1', done, 'canceled', 'not_started')] })).pages.history).toEqual({ hint: '2 steps need attention', mark: 'needs' });
    // The Queue shows only the run that finished last, so an older one that was canceled asks for nothing.
    expect(moonFacts(status({ runs: [run('r2', done, 'done'), run('r1', done, 'canceled')] })).pages.history).toEqual({ hint: 'Nothing needs you', mark: null });
  });

  it('reads the next schedule and the schedules that need you', () => {
    const recurring = { enabled: true, next_at: '2027-01-02T06:30:00Z', waiting_count: 0, problem_count: 0 };
    expect(moonFacts(status({ recurring })).pages.schedules).toEqual({ hint: 'Next at 06:30', mark: null });
    expect(moonFacts(status({ timezone: 'Asia/Jerusalem', recurring })).pages.schedules?.hint).toBe('Next at 08:30');
    expect(moonFacts(status({ recurring: { ...recurring, problem_count: 2 } })).pages.schedules).toEqual({ hint: '2 schedules need you', mark: 'needs' });
    expect(moonFacts(status({ recurring: { ...recurring, enabled: false } })).pages.schedules).toBeUndefined();
    expect(moonFacts(status({ recurring: { ...recurring, next_at: null } })).pages.schedules).toBeUndefined();
    expect(moonFacts(status()).pages.schedules).toBeUndefined();
  });

  it('passes on the data-at-risk signal and the health of the service', () => {
    expect(moonFacts(status({ data_at_risk: true })).atRisk).toBe(true);
    expect(moonFacts(status()).atRisk).toBe(false);
    expect(moonFacts(status({ healthy: false })).online).toBe(false);
    expect(moonFacts(status()).online).toBe(true);
  });

  it('has a hint for no page that the app cannot know', () => {
    expect(Object.keys(moonFacts(status()).pages).sort()).toEqual(['history', 'runs']);
  });
});
