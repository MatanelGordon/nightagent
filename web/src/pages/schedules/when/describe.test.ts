import { describe, expect, it } from 'vitest';
import type { Rule } from '../api';
import { describeWhen, type WhenInput } from './describe';

const item = (schedule: Rule | null | undefined, extra: Partial<WhenInput> = {}): WhenInput =>
  ({ type: schedule?.type ?? '', summary: 'Summary text', timezone: 'UTC', schedule, ...extra });
const ALL = [true, true, true, true, true, true, true];
const days = (...names: number[]) => ALL.map((_, i) => names.includes(i));
const WINTER = '2027-01-15T12:00:00Z';
const SUMMER = '2027-07-15T12:00:00Z';

describe('describeWhen: daily and weekly', () => {
  it.each([
    [{ type: 'daily', at: '23:00' }, 'daily', 'Every day at 23:00', ALL, '23:00'],
    [{ type: 'daily', at: '00:00' }, 'daily', 'Every day at 00:00', ALL, '00:00'],
    [{ type: 'weekly', days: ['Monday'], at: '11:00' }, 'weekly', 'Every Monday at 11:00', days(1), '11:00'],
    [{ type: 'weekly', days: ['Friday', 'Monday', 'Wednesday'], at: '09:00' }, 'weekly', 'Monday, Wednesday and Friday at 09:00', days(1, 3, 5), '09:00'],
    [{ type: 'weekly', days: ['Friday', 'Tuesday', 'Monday', 'Thursday', 'Wednesday'], at: '23:00' }, 'weekly', 'Monday to Friday at 23:00', days(1, 2, 3, 4, 5), '23:00'],
    [{ type: 'weekly', days: ['Sunday', 'Friday', 'Saturday'], at: '07:30' }, 'weekly', 'Friday to Sunday at 07:30', days(0, 5, 6), '07:30'],
    [{ type: 'weekly', days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'], at: '06:00' }, 'weekly', 'Every day at 06:00', ALL, '06:00'],
    [{ type: 'weekly', days: ['Monday', 'Funday'], at: '11:00' }, 'weekly', 'Every Monday at 11:00', days(1), '11:00']
  ] as const)('%j', (rule, kind, sentence, expectedDays, time) => {
    expect(describeWhen(item(rule as Rule))).toEqual({ kind, sentence, days: expectedDays, time });
  });
});

describe('describeWhen: cron', () => {
  it('says the expression and keeps its code', () => {
    expect(describeWhen(item({ type: 'cron', expression: '0 0 * * *' }))).toEqual({ kind: 'cron', sentence: 'Every day at 00:00', code: '0 0 * * *' });
    expect(describeWhen(item({ type: 'cron', expression: '0 9 13 * 5' })).sentence).toBe('On the 13th of the month, and also every Friday, at 09:00');
    expect(describeWhen(item({ type: 'cron', expression: '*/15 9-17 * * 1-5' })).sentence).toBe('Monday to Friday, every 15 minutes from 09:00 to 17:45');
    expect(describeWhen(item({ type: 'cron', expression: '*/7 * * * *' })).sentence).toBe('Every 7 minutes from minute 0 to 56 of every hour');
    expect(describeWhen(item({ type: 'cron', expression: '0 9 31 2 *' })).sentence).toBe('On the 31st of February at 09:00');
  });

  it.each(['0 9 * *', '0 25 * * *', '5/2 * * * *', '5-1 * * * *', '@daily', '0 2 L * *', ''])('has no sentence for %j but keeps its code', (expression) => {
    expect(describeWhen(item({ type: 'cron', expression }))).toEqual({ kind: 'cron', sentence: '', code: expression });
  });
});

describe('describeWhen: interval', () => {
  const every = (value: string, anchor = '2027-01-02T00:00:00Z', extra: Partial<WhenInput> = {}) =>
    describeWhen(item({ type: 'interval', every: value, anchor }, extra), { at: WINTER });
  const minutes = (...times: string[]) => times.map((t) => Number(t.slice(0, 2)) * 60 + Number(t.slice(3)));

  it.each([
    ['6h', 'Every 6 hours, at 00:00, 06:00, 12:00 and 18:00', minutes('00:00', '06:00', '12:00', '18:00')],
    ['1h', 'Every hour, first at 00:00 each day', Array.from({ length: 24 }, (_, i) => i * 60)],
    ['90m', 'Every 90 minutes, first at 00:00 each day', minutes('00:00', '01:30', '03:00', '04:30', '06:00', '07:30', '09:00', '10:30', '12:00', '13:30', '15:00', '16:30', '18:00', '19:30', '21:00', '22:30')],
    ['1d', 'Every 24 hours, at 00:00', [0]],
    ['12h', 'Every 12 hours, at 00:00 and 12:00', minutes('00:00', '12:00')],
    ['30m', 'Every 30 minutes, first at 00:00 each day', Array.from({ length: 48 }, (_, i) => i * 30)]
  ])('%s has marks of the same time every day', (value, sentence, strip) => {
    expect(every(value)).toEqual({ kind: 'interval', sentence, strip });
  });

  it('says that the times are the present ones where the clock changes', () => {
    const berlin = (value: string) => every(value, '2027-01-02T08:00:00Z', { timezone: 'Europe/Berlin' }).sentence;
    expect(berlin('1d')).toBe('Every 24 hours, now at 09:00');
    expect(berlin('12h')).toBe('Every 12 hours, now at 09:00 and 21:00');
    expect(every('1d', '2027-01-02T08:00:00Z', { timezone: 'Asia/Kolkata' }).sentence).toBe('Every 24 hours, at 13:30');
  });

  it('knows a clock change that is weeks or months away, and one that does not move the times', () => {
    const sentence = (value: string, timezone: string, at: string) =>
      describeWhen(item({ type: 'interval', every: value, anchor: '2027-01-02T00:00:00Z' }, { timezone }), { at }).sentence;
    for (const [zone, at] of [['Europe/Berlin', '2027-04-10T12:00:00Z'], ['Europe/Berlin', '2027-10-20T12:00:00Z'], ['America/New_York', '2027-03-20T12:00:00Z'], ['America/Santiago', '2027-10-01T12:00:00Z']]) {
      expect(sentence('12h', zone, at), `${zone} ${at}`).toContain(', now at ');
    }
    expect(sentence('1h', 'Europe/Berlin', '2027-04-10T12:00:00Z')).toBe('Every hour, first at 00:00 each day');
    expect(sentence('12h', 'UTC', '2027-04-10T12:00:00Z')).toBe('Every 12 hours, at 00:00 and 12:00');
  });

  it('starts the marks at the time of the anchor', () => {
    expect(every('6h', '2027-01-02T09:20:00Z').strip).toEqual(minutes('03:20', '09:20', '15:20', '21:20'));
  });

  it.each([['1m', 'Every minute'], ['15m', 'Every 15 minutes'], ['29m', 'Every 29 minutes, counted from 2 Jan 2027 00:00'], ['30s', 'Every 30 seconds']])('%s is dense', (value, sentence) => {
    expect(every(value)).toEqual({ kind: 'interval', sentence, dense: true });
  });

  it.each([
    ['7h', 'Every 7 hours, counted from 2 Jan 2027 09:00'],
    ['2d', 'Every 2 days, counted from 2 Jan 2027 09:00'],
    ['1w', 'Every week, counted from 2 Jan 2027 09:00'],
    ['2w', 'Every 2 weeks, counted from 2 Jan 2027 09:00']
  ])('%s has no marks and says where it counts from', (value, sentence) => {
    expect(every(value, '2027-01-02T09:00:00Z')).toEqual({ kind: 'interval', sentence });
  });

  it('counts from the wall time of the zone of the schedule', () => {
    const view = every('7h', '2027-01-02T09:00:00Z', { timezone: 'Asia/Kolkata' });
    expect(view.sentence).toBe('Every 7 hours, counted from 2 Jan 2027 14:30');
  });

  it('passes midnight in the zone', () => {
    // 22:00 UTC is 03:30 in Kolkata, so the 6 hour marks are 03:30, 09:30, 15:30, 21:30.
    const view = every('6h', '2027-01-02T22:00:00Z', { timezone: 'Asia/Kolkata' });
    expect(view.strip).toEqual(minutes('03:30', '09:30', '15:30', '21:30'));
    // In Tokyo (+9) the anchor 22:00 UTC is 07:00, and the marks go over midnight: 01:00, 07:00, 13:00, 19:00.
    expect(every('6h', '2027-01-02T22:00:00Z', { timezone: 'Asia/Tokyo' }).strip).toEqual(minutes('01:00', '07:00', '13:00', '19:00'));
    // A 12 hour interval in New York (-5): anchor 03:00 UTC is 22:00 the day before.
    expect(every('12h', '2027-01-02T03:00:00Z', { timezone: 'America/New_York' }).strip).toEqual(minutes('10:00', '22:00'));
  });

  it('moves the marks by an hour after a clock change', () => {
    const rule: Rule = { type: 'interval', every: '6h', anchor: '2027-01-02T00:00:00Z' };
    const berlin = (at: string) => describeWhen(item(rule, { timezone: 'Europe/Berlin' }), { at, serviceZone: 'UTC' });
    expect(berlin(WINTER).strip).toEqual(minutes('01:00', '07:00', '13:00', '19:00'));
    expect(berlin(WINTER).offset).toBe('GMT+1');
    expect(berlin(SUMMER).strip).toEqual(minutes('02:00', '08:00', '14:00', '20:00'));
    expect(berlin(SUMMER).offset).toBe('GMT+2');
  });

  it('uses the half hour offset of India for the marks', () => {
    const view = describeWhen(item({ type: 'interval', every: '12h', anchor: '2027-01-02T00:00:00Z' }, { timezone: 'Asia/Kolkata' }), { at: WINTER, serviceZone: 'UTC' });
    expect(view.strip).toEqual(minutes('05:30', '17:30'));
    expect(view.offset).toBe('GMT+5:30');
  });

  it.each([
    ['6x', '2027-01-02T00:00:00Z'], ['0h', '2027-01-02T00:00:00Z'], ['h', '2027-01-02T00:00:00Z'], ['6h', 'yesterday'], ['6h', ''], ['6h', '2027-01-02']
  ])('falls back to the summary for %s from %j', (value, anchor) => {
    expect(describeWhen(item({ type: 'interval', every: value, anchor }))).toEqual({ kind: 'interval', sentence: 'Summary text' });
  });

  it('gives no marks for a zone it does not know', () => {
    expect(every('6h', '2027-01-02T00:00:00Z', { timezone: 'Mars/Base' })).toEqual({ kind: 'interval', sentence: 'Every 6 hours' });
    expect(every('7h', '2027-01-02T00:00:00Z', { timezone: 'Mars/Base' }).sentence).toBe('Every 7 hours');
  });

  it('does not walk over a large number of marks', () => {
    expect(every('1s').strip).toBeUndefined();
    expect(every('9999999999w', '2027-01-02T00:00:00Z').sentence).toContain('Every 9999999999 weeks');
  });
});

describe('describeWhen: script, unknown and errors', () => {
  it('says a script', () => {
    expect(describeWhen(item({ type: 'script' }))).toEqual({ kind: 'script', sentence: 'When its script says' });
  });

  it.each([
    ['an older server', undefined], ['settings that could not be read', null]
  ])('uses the summary for %s', (_name, schedule) => {
    expect(describeWhen(item(schedule))).toEqual({ kind: 'unknown', sentence: 'Summary text' });
  });

  it('is unknown for a type it does not know, and empty without a summary', () => {
    expect(describeWhen(item({ type: 'lunar' } as Rule)).kind).toBe('unknown');
    expect(describeWhen({ type: '', timezone: 'UTC' })).toEqual({ kind: 'unknown', sentence: '' });
  });

  it('carries the sentence of the issue', () => {
    const issue = { code: 'invalid_schedule', error: 'The hour field "25" is invalid.' };
    expect(describeWhen(item({ type: 'cron', expression: '0 25 * * *' }, { issue }))).toEqual({ kind: 'cron', sentence: '', code: '0 25 * * *', error: issue.error });
    expect(describeWhen(item(null, { issue })).error).toBe(issue.error);
  });

  it.each([
    {}, { type: 'daily' }, { type: 'weekly' }, { type: 'weekly', days: 'Monday' }, { type: 'cron' }, { type: 'cron', expression: 5 },
    { type: 'interval' }, { type: 'interval', every: 6, anchor: 5 }, { type: 'daily', at: 5 }, 'daily', 7, []
  ])('does not throw for %j', (schedule) => {
    expect(() => describeWhen(item(schedule as unknown as Rule))).not.toThrow();
    expect(() => describeWhen({ type: 5, summary: 7, timezone: null, schedule, issue: 'x' } as unknown as WhenInput, { serviceZone: 5 as unknown as string, at: {} as unknown as Date })).not.toThrow();
  });
});

describe('describeWhen: offset', () => {
  const offset = (timezone: string, serviceZone: string | undefined, at = WINTER) =>
    describeWhen(item({ type: 'script' }, { timezone }), { serviceZone, at }).offset;

  it.each([
    ['Asia/Jerusalem', 'UTC', WINTER, 'GMT+2'], ['Asia/Jerusalem', 'UTC', SUMMER, 'GMT+3'], ['Asia/Kolkata', 'UTC', WINTER, 'GMT+5:30'],
    ['America/Sao_Paulo', 'UTC', WINTER, 'GMT-3'], ['America/St_Johns', 'UTC', WINTER, 'GMT-3:30'], ['UTC', 'Europe/Berlin', WINTER, 'GMT+0'],
    ['Europe/London', 'Asia/Tokyo', WINTER, 'GMT+0'], ['Asia/Kathmandu', 'UTC', WINTER, 'GMT+5:45']
  ])('%s against %s at %s is %s', (timezone, service, at, expected) => {
    expect(offset(timezone, service, at)).toBe(expected);
  });

  it('is undefined for the same zone, an unknown zone or a missing zone', () => {
    expect(offset('UTC', 'UTC')).toBeUndefined();
    expect(offset('Europe/Berlin', 'Europe/Berlin')).toBeUndefined();
    expect(offset('Mars/Base', 'UTC')).toBeUndefined();
    expect(offset('Europe/Berlin', 'Mars/Base')).toBeUndefined();
    expect(offset('Europe/Berlin', undefined)).toBeUndefined();
    expect(offset('', 'UTC')).toBeUndefined();
  });

  it('takes the moment as a date, a number or a text', () => {
    const view = (at: string | number | Date) => describeWhen(item({ type: 'script' }, { timezone: 'Europe/Berlin' }), { serviceZone: 'UTC', at }).offset;
    expect(view(new Date(SUMMER))).toBe('GMT+2');
    expect(view(Date.parse(SUMMER))).toBe('GMT+2');
    expect(view(SUMMER)).toBe('GMT+2');
  });
});
