import { describe, expect, it } from 'vitest';
import type { StatusResponse } from '../timeline/run-data';
import {
  hasNextRun, missedText, nextRunOf, noNextRun, noRunReason, queuedState, runTime, waitingState, willRun, type NextRun
} from './nightly';

const status = (more: Partial<StatusResponse> = {}): StatusResponse => ({ runs: [], timezone: 'UTC', healthy: true, ...more });
const planned: NextRun = { read: true, at: '2026-12-26T10:00:00Z', timezone: 'UTC' };
const behind: NextRun = { ...planned, nightly: { ok: true, behind: '2026-12-25_1000' } };
const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };
const fault: NextRun = { ...noDays, nightly: { ok: false, code: 'fault' } };
const unexplained: NextRun = { read: true, at: '', timezone: 'UTC' };
const faultReason = 'NightAgent could not save its state. Restart it; the Logs page has the details.';

describe('the next nightly start', () => {
  it('keeps what the status says about it', () => {
    const nightly = { ok: true, missed: { at: '2026-12-25T10:00:00Z', code: 'failed' } };
    expect(nextRunOf(status({ next: planned.at, nightly }))).toEqual({ ...planned, nightly });
    expect(nextRunOf(status({ next: '0001-01-01T00:00:00Z' }))).toEqual(unexplained);
    expect(nextRunOf({ next: planned.at } as StatusResponse)).toEqual({ ...planned, timezone: '' });
  });

  it.each([
    ['a next start', planned, true, '', 'Will run Sat 26 Dec 10:00'],
    ['a next start behind a run', behind, true, '', 'Will run Sat 26 Dec 10:00'],
    ['no weekday', noDays, false, 'No weekday is selected in the schedule.', ''],
    ['a fault', fault, false, faultReason, ''],
    ['no reason given', unexplained, false, 'No nightly run is scheduled.', ''],
    ['a status that was never read', noNextRun, false, '', '']
  ])('says whether one comes, with %s', (_name, next, comes, reason, text) => {
    expect(hasNextRun(next)).toBe(comes);
    expect(noRunReason(next)).toBe(reason);
    expect(willRun(next)).toBe(text);
  });

  it("gives its time in NightAgent's time zone", () => {
    expect(runTime({ ...planned, timezone: 'Pacific/Honolulu' })).toBe('Sat 26 Dec 00:00');
  });

  it.each([
    ['not_running', 'NightAgent was not running.'],
    ['run_active', 'another run was still going.'],
    ['invalid_prompt', 'a prompt could not run. The Logs page has the details.'],
    ['failed', 'the Logs page has the details.'],
    ['a_later_code', 'the Logs page has the details.']
  ])('explains a night that did not start: %s', (code, reason) => {
    const next = { ...planned, nightly: { ok: true, missed: { at: '2026-12-25T10:00:00Z', code } } };
    expect(missedText(next)).toBe(`The run of Fri 25 Dec 10:00 did not start: ${reason}`);
  });

  it('says nothing about nights without a miss', () => {
    expect([noNextRun, planned, noDays].map(missedText)).toEqual(['', '', '']);
  });
});

describe('when a prompt runs', () => {
  it.each([
    ['no weekday comes first', { ...noDays, nightly: { ok: false, code: 'no_days', behind: '2026-12-25_1000' } } as NextRun, 'Waiting: no run scheduled', 'No weekday is selected in the schedule.'],
    ['a fault', fault, 'Waiting: no run scheduled', faultReason],
    ['a run that goes on without it', behind, 'Waits for a run: the next one starts Sat 26 Dec 10:00', ''],
    ['a next start', planned, 'Runs at Sat 26 Dec 10:00 (next run)', ''],
    ['a status that was never read', noNextRun, 'The next run could not be read.', '']
  ])('says it for a queued prompt: %s', (_name, next, text, reason) => {
    expect(queuedState(next)).toEqual({ text, reason });
  });

  it.each([
    ['a draft', { queued: false, runs: false }, planned, 'Draft', ''],
    ['a file from before the server said so', { queued: false }, planned, 'Draft', ''],
    ['a draft without a next start', { queued: false, runs: false }, noDays, 'Draft', ''],
    ['a file that runs by its name', { queued: false, runs: true }, planned, 'Will run Sat 26 Dec 10:00', ''],
    ['the same without a next start', { queued: false, runs: true }, noDays, 'Waiting: no run scheduled', 'No weekday is selected in the schedule.'],
    ['the same before the status was read', { queued: false, runs: true }, noNextRun, 'The next run could not be read.', ''],
    ['a file whose copy is queued', { queued: true, runs: false }, planned, 'copy queued', '']
  ])('says it for a waiting file: %s', (_name, item, next, text, reason) => {
    expect(waitingState(item, next)).toEqual({ text, reason });
  });
});
