import { describe, expect, it } from 'vitest';
import type { When } from '../queue/types';
import type { StatusResponse } from '../timeline/run-data';
import {
  hasNextRun, hoursText, missedText, nextRunOf, noNextRun, noRunReason, rowText, rowsText, runTime, standing, starts, stepStanding, waitingState, weekText,
  type NextRun
} from './hours';

const status = (more: Partial<StatusResponse> = {}): StatusResponse => ({ runs: [], timezone: 'UTC', healthy: true, ...more });
const planned: NextRun = { read: true, at: '2026-12-27T00:00:00Z', timezone: 'UTC' };
const noDays: NextRun = { read: true, at: '', timezone: 'UTC', nightly: { ok: false, code: 'no_days' } };
const fault: NextRun = { ...noDays, nightly: { ok: false, code: 'fault' } };
const unexplained: NextRun = { read: true, at: '', timezone: 'UTC' };
const noWeekday = 'No weekday is chosen for the working hours.';
const faultReason = 'NightAgent could not save its state. Restart it; the Activity page has the details.';
// Saturday 26 December 2026, 00:20 in UTC.
const now = Date.parse('2026-12-26T00:20:00Z');

describe('the working hours', () => {
  it('keeps what the status says about them', () => {
    const nightly = { ok: true, missed: { at: '2026-12-25T00:00:00Z', code: 'not_running' } };
    const hours = { open: true, closes: '2026-12-26T07:30:00Z', opens: planned.at };
    expect(nextRunOf(status({ next: planned.at, nightly, hours }))).toEqual({ ...planned, nightly, hours });
    expect(nextRunOf(status({ next: '0001-01-01T00:00:00Z' }))).toEqual(unexplained);
    expect(nextRunOf({ next: planned.at } as StatusResponse)).toEqual({ ...planned, timezone: '' });
  });

  it.each([
    ['hours that will open', planned, true, ''],
    ['no weekday', noDays, false, noWeekday],
    ['a fault', fault, false, faultReason],
    ['no reason given', unexplained, false, 'No working hours are set.'],
    ['a status that was never read', noNextRun, false, '']
  ])('says whether they come, with %s', (_name, next, comes, reason) => {
    expect(hasNextRun(next)).toBe(comes);
    expect(noRunReason(next)).toBe(reason);
  });

  it("gives their time in NightAgent's time zone", () => {
    expect(runTime({ ...planned, timezone: 'Pacific/Honolulu' })).toBe('Sat 26 Dec 14:00 HST');
  });

  it.each([
    ['open until a time today', { ...planned, hours: { open: true, closes: '2026-12-26T07:30:00Z' } }, 'Queued prompts start immediately. Working hours close at 07:30 UTC.'],
    ['open until tomorrow', { ...planned, hours: { open: true, closes: '2026-12-27T07:30:00Z' } }, 'Queued prompts start immediately. Working hours close at Sun 27 Dec 07:30 UTC.'],
    ['open and never closing', { ...planned, hours: { open: true } }, 'Queued prompts start immediately.'],
    ['closed', { ...planned, hours: { open: false, opens: planned.at } }, 'Queued prompts start Sun 27 Dec 00:00 UTC.'],
    ['a service that does not say', planned, 'Queued prompts start Sun 27 Dec 00:00 UTC.'],
    ['no weekday', { ...noDays, hours: { open: false } }, noWeekday],
    ['a status that was never read', noNextRun, 'The working hours could not be read.']
  ])('says whether prompts start by themselves now: %s', (_name, next, text) => {
    expect(hoursText(next as NextRun, now)).toBe(text);
  });

  it('says which working hours passed without NightAgent', () => {
    const next = { ...planned, nightly: { ok: true, missed: { at: '2026-12-25T00:00:00Z', code: 'not_running' } } };
    expect(missedText(next)).toBe('NightAgent was not running in the working hours of Fri 25 Dec 00:00 UTC, so nothing started then.');
    expect([noNextRun, planned, noDays].map(missedText)).toEqual(['', '', '']);
  });
});

describe('where a prompt stands', () => {
  it.each<[string, When | undefined, string, string]>([
    ['it starts at the next tick', { code: 'next' }, 'Next', 'Starts right away.'],
    ['a run is active', { code: 'next', behind: '2026-12-26_0014' }, 'Next', 'Starts after run 2026-12-26_0014.'],
    ['it waits for one prompt', { code: 'after', after: ['2b tests.md'] }, 'After 2b tests.md', 'Starts after 2b tests.md.'],
    ['it joins three', { code: 'after', after: ['1a', '1b', '1c'], at: planned.at }, 'After 1a, 1b and 1c', 'Starts after 1a, 1b and 1c.'],
    ['the hours are closed', { code: 'hours', at: planned.at }, 'Sun 27 Dec 00:00 UTC', 'Starts Sun 27 Dec 00:00 UTC, when working hours begin.'],
    ['its start failed', { code: 'retry', at: '2026-12-26T00:25:00Z' }, 'Tries again 00:25 UTC', 'Its start failed. NightAgent tries again 00:25 UTC.'],
    ['it cannot run', { code: 'blocked', issue: 'The prompt is empty' }, 'Cannot run: The prompt is empty', 'It cannot run: The prompt is empty'],
    ['it waits for a step of a run', { code: 'after', after: ['2b-tests.md', '3c review.md'] }, 'After 2b-tests.md and 3c review.md', 'Starts after 2b-tests.md and 3c review.md.'],
    ['the step it waits for failed', { code: 'blocked', issue: '2b-tests failed', step: { run: '2026-12-26_0000', step: '2b-tests.md' }, retry: true }, '2b-tests failed', 'It waits for a step that will not be done: 2b-tests failed.'],
    ['a service that does not say', undefined, '', '']
  ])('says it in a few words and as a sentence: %s', (_name, when, short, sentence) => {
    expect(standing(when, planned, now)).toBe(short);
    expect(starts(when, planned, now)).toBe(sentence);
  });

  it('gives the reason when nothing starts it', () => {
    expect(standing({ code: 'none' }, noDays)).toBe('Nothing starts it');
    expect(starts({ code: 'none' }, noDays)).toBe(`Nothing starts it. ${noWeekday}`);
    expect(starts({ code: 'none' }, fault)).toBe(`Nothing starts it. ${faultReason}`);
  });

  it.each([
    ['done today', { status: 'done', finished: '2026-12-26T00:12:00Z' }, [], false, 'Done 00:12 UTC'],
    ['done on another day', { status: 'done', finished: '2026-12-24T23:40:00Z' }, [], false, 'Done Thu 24 Dec 23:40 UTC'],
    ['failed', { status: 'failed', finished: '2026-12-26T00:13:00Z' }, [], false, 'Failed 00:13 UTC'],
    ['stopped by a person', { status: 'canceled', finished: '2026-12-26T00:15:00Z' }, [], false, 'Canceled 00:15 UTC'],
    ['skipped', { status: 'skipped' }, [], false, 'Skipped'],
    ['never started', { status: 'not_started' }, [], false, 'Not started'],
    ['not started before closing time', { status: 'moved' }, [], false, 'Went on in the queue'],
    ['running', { status: 'running', started: '2026-12-26T00:14:00Z' }, [], false, 'Running since 00:14 UTC'],
    ['waiting for the usage limit', { status: 'waiting_for_budget', next: '2026-12-26T01:00:00Z' }, [], false, 'Waits for the usage limit until 01:00 UTC'],
    ['trying again', { status: 'retrying', next: '2026-12-26T00:30:00Z' }, [], false, 'Tries again 00:30 UTC'],
    ['trying again at a time not yet set', { status: 'retrying', next: '0001-01-01T00:00:00Z' }, [], false, 'Tries again soon'],
    ['the next step', { status: 'queued' }, [], false, 'Next'],
    ['behind another step', { status: 'queued' }, ['2b-tests.md'], false, 'After 2b-tests.md'],
    ['in a paused run', { status: 'queued' }, [], true, 'Paused'],
    ['ready without a free lane', { status: 'queued', waits_for: 'lane' as const }, [], false, 'Waiting for a free lane'],
    ['behind another step, whatever the lanes', { status: 'queued', waits_for: 'lane' as const }, ['2b-tests.md'], false, 'After 2b-tests.md'],
    ['in a paused run, whatever the lanes', { status: 'queued', waits_for: 'lane' as const }, [], true, 'Paused'],
    ['running, whatever the lanes', { status: 'running', waits_for: 'lane' as const, started: '2026-12-26T00:14:00Z' }, [], false, 'Running since 00:14 UTC'],
    ['running, while its folder does not answer', { status: 'running', waits_for: 'folder' as const, started: '2026-12-26T00:14:00Z' }, [], false, 'Waiting for the folder'],
    ['the same in a paused run', { status: 'running', waits_for: 'folder' as const, started: '2026-12-26T00:14:00Z' }, [], true, 'Waiting for the folder'],
    ['waits for its project', { status: 'queued', waits_for: 'project' as const, behind: { run: 'r', step: '1a-plan.md', label: '1a', project: 'Web shop' } }, [], false, 'Waits for 1a in Web shop'],
    ['waits for its project, without the step', { status: 'queued', waits_for: 'project' as const }, [], false, 'Waits for another prompt in the project'],
    ['behind another step, whatever the project', { status: 'queued', waits_for: 'project' as const }, ['2b-tests.md'], false, 'After 2b-tests.md'],
    ['in a paused run, whatever the project', { status: 'queued', waits_for: 'project' as const }, [], true, 'Paused'],
    ['done, whatever it waited for', { status: 'done', waits_for: 'folder' as const, finished: '2026-12-26T00:12:00Z' }, [], false, 'Done 00:12 UTC']
  ])('says it for a step of a run: %s', (_name, step, after, paused, text) => {
    expect(stepStanding(step, { after, paused }, planned, now)).toBe(text);
  });

  it('says a row of the hours in words, and 24 hours when it stops in the minute it starts', () => {
    expect(rowText('Sun-Thu 18:30-07:30')).toBe('Sun–Thu 18:30–07:30');
    expect(rowText('Mon,Wed,Fri-Sat 09:00-17:00')).toBe('Mon,Wed,Fri–Sat 09:00–17:00');
    expect(rowText('Fri-Sat 09:00-09:00')).toBe('Fri–Sat 24 hours from 09:00');
    expect(rowText('Every day 00:00-00:00')).toBe('Every day 24 hours from 00:00');
    expect(rowsText(['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'])).toBe('Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00');
    expect(rowsText([])).toBe('');
  });

  it('says the hours of the week as the status gives them, and nothing without them', () => {
    const windows = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
    expect(weekText({ ...planned, hours: { open: false, opens: planned.at, windows } })).toBe('Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00');
    expect(weekText(nextRunOf(status({ next: planned.at, hours: { open: true, windows: ['Mon 08:00-12:00'] } })))).toBe('Mon 08:00–12:00');
    expect(weekText({ ...noDays, hours: { open: false, windows: [] } })).toBe('');
    expect(weekText(planned)).toBe('');
    expect(weekText(noNextRun)).toBe('');
  });

  it.each([
    ['a draft', { queued: false, runs: false }, planned, '', ''],
    ['a file from before the server said so', { queued: false }, planned, '', ''],
    ['a draft without working hours', { queued: false, runs: false }, noDays, '', ''],
    ['a file that runs by its name', { queued: false, runs: true }, planned, 'Starts Sun 27 Dec 00:00 UTC', ''],
    ['the same without working hours', { queued: false, runs: true }, noDays, 'Nothing starts it', noWeekday],
    ['the same before the status was read', { queued: false, runs: true }, noNextRun, 'The working hours could not be read.', ''],
    ['a file whose copy is in the queue', { queued: true, runs: false }, planned, 'copy in the queue', '']
  ])('says it for a waiting file: %s', (_name, item, next, text, reason) => {
    expect(waitingState(item, next)).toEqual({ text, reason });
  });
});
