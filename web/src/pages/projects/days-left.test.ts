import { describe, expect, it } from 'vitest';
import type { Project } from './api';
import { daysLeft, saying, standing } from './days-left';
import { project } from './project-test-data';

const now = new Date('2027-01-02T12:00:00Z');
const at = (ms: number) => new Date(now.getTime() + ms).toISOString();
const HOUR = 3600 * 1000;
const temporary = (status: Partial<Project['status']>): Project => {
  const base = project('t', 'T', '/srv/t');
  return { ...base, temporary: { days: 7 }, status: { ...base.status, ...status } };
};

describe('the days left of a temporary project', () => {
  it('is null for a project that is not temporary', () => {
    expect(daysLeft(project('t', 'T', '/srv/t'), now)).toBeNull();
  });

  it.each([
    ['exactly 5 days', 5 * 24 * HOUR, '5 days left'],
    ['a little over 4 days rounds up', 4 * 24 * HOUR + 1, '5 days left'],
    ['one day', 24 * HOUR, '1 day left'],
    ['less than a day', HOUR, '1 day left'],
    ['one millisecond', 1, '1 day left'],
    ['now', 0, 'Time is over'],
    ['past', -HOUR, 'Time is over']
  ])('says %s', (_name, ms, words) => {
    expect(daysLeft(temporary({ trash_at: at(ms) }), now)?.words).toBe(words);
  });

  const ahead = 'This project was made at 2027-01-05 10:00 UTC, which is more than a day ahead, so its days are not counted. Correct the clock of this machine.';
  const failed = 'NightAgent could not read the whole folder of this project at 2027-01-02 10:00 UTC, so no new warning begins. It tries again once a day.';

  it('says days not counting, with the sentences, when the times are missing', () => {
    expect(daysLeft(temporary({ held: [ahead] }), now)).toEqual({ words: 'days not counting', warned: false, held: [ahead] });
  });

  it('keeps the days and the warning when only the measurement failed', () => {
    const left = daysLeft(temporary({ held: [failed], trash_at: at(2 * 24 * HOUR), warned: true }), now);
    expect(left).toEqual({ words: '2 days left', warned: true, held: [failed] });
    expect(saying(left!)).toBe('2 days left · ending soon');
  });

  it('begins the words of the list with a capital letter', () => {
    expect(standing(daysLeft(temporary({ held: [ahead] }), now)!)).toBe('Days not counting');
    expect(standing(daysLeft(temporary({}), now)!)).toBe('Not counted yet');
    expect(standing(daysLeft(temporary({ trash_at: at(24 * HOUR) }), now)!)).toBe('1 day left');
  });

  it('has a word for a time that is missing without a reason', () => {
    expect(daysLeft(temporary({}), now)?.words).toBe('not counted yet');
  });

  it('does not say ending soon once the time is over', () => {
    const over = daysLeft({ temporary: { days: 7 }, status: { folder: 'ok', warned: true, trash_at: '2027-01-01T00:00:00Z' } }, new Date('2027-01-02T00:00:00Z'))!;
    expect(saying(over)).toBe('Time is over');
  });

  it('says ending soon in words when warned', () => {
    const left = daysLeft(temporary({ trash_at: at(2 * 24 * HOUR), warned: true }), now)!;
    expect(saying(left)).toBe('2 days left · ending soon');
    expect(saying(daysLeft(temporary({ trash_at: at(2 * 24 * HOUR) }), now)!)).toBe('2 days left');
  });
});
