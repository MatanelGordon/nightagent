import { describe, expect, it } from 'vitest';
import { cronWords, parseCron, weekdaysWords } from './cron';

const SAMPLES: Array<[string, string]> = [
  // times
  ['0 9 * * *', 'Every day at 09:00'],
  ['0 0 * * *', 'Every day at 00:00'],
  ['30 9,12,17 * * *', 'Every day at 09:30, 12:30 and 17:30'],
  ['0 9,12,17 * * *', 'Every day at 09:00, 12:00 and 17:00'],
  ['0,30 9-10 * * *', 'Every day at 09:00, 09:30, 10:00 and 10:30'],
  ['0 0,1,2,3,5 * * *', 'Every day at 00:00, 01:00, 02:00, 03:00 and 05:00'],
  ['0 * * * *', 'Every hour'],
  ['5 * * * *', 'Every hour at minute 5'],
  ['0 9-17 * * *', 'Every hour from 09:00 to 17:00'],
  ['30 9-17 * * *', 'Every hour from 09:30 to 17:30'],
  ['0 0-22/2 * * *', 'Every 2 hours from 00:00 to 22:00'],
  ['0 */6 * * *', 'Every day at 00:00, 06:00, 12:00 and 18:00'],
  ['*/15 * * * *', 'Every 15 minutes'],
  ['* * * * *', 'Every minute'],
  ['*/1 * * * *', 'Every minute'],
  ['*/15 9-17 * * *', 'Every 15 minutes from 09:00 to 17:45'],
  ['*/15 9 * * *', 'Every day at 09:00, 09:15, 09:30 and 09:45'],
  ['*/5 9 * * *', 'Every 5 minutes from 09:00 to 09:55'],
  ['*/15 9,12,15 * * *', 'Every 15 minutes in the hours 9, 12 and 15'],
  ['5-50/5 9 * * *', 'Every 5 minutes from 09:05 to 09:50'],
  ['1-59/2 * * * *', 'Every 2 minutes from minute 1 to 59 of every hour'],
  ['1-59/2 9-17 * * *', 'Every 2 minutes from minute 1 to 59 of every hour from 9 to 17'],
  ['1-59/2 9,12,15 * * *', 'Every 2 minutes from minute 1 to 59 of the hours 9, 12 and 15'],
  ['*/7 * * * *', 'Every 7 minutes from minute 0 to 56 of every hour'],
  ['5,10,40 * * * *', 'At minutes 5, 10 and 40 of every hour'],
  ['5,10,40 9-17 * * *', 'At minutes 5, 10 and 40 of every hour from 9 to 17'],
  ['5,10,40 9,12 * * *', 'At minutes 5, 10 and 40 of the hours 9 and 12'],
  // days of the week
  ['0 9 * * MON', 'Every Monday at 09:00'],
  ['0 9 * * mon-fri', 'Monday to Friday at 09:00'],
  ['0 9 * * 5-7', 'Friday to Sunday at 09:00'],
  ['0 9 * * 0,6', 'Sunday and Saturday at 09:00'],
  ['0 9 * * 1,3,5', 'Monday, Wednesday and Friday at 09:00'],
  ['0 9 * * 1,2,3,5', 'Monday, Tuesday, Wednesday and Friday at 09:00'],
  ['0 9 * * 0-7', 'Every day at 09:00'],
  ['*/15 9-17 * * 1-5', 'Monday to Friday, every 15 minutes from 09:00 to 17:45'],
  ['*/15 * * * 1', 'Every Monday, every 15 minutes'],
  // days of the month
  ['0 9 1,15 * *', 'On the 1st and 15th of the month at 09:00'],
  ['0 9 1-7 * *', 'On the 1st to the 7th of the month at 09:00'],
  ['0 9 11,12,13,21,22,23,31 * *', 'On the 11th to the 13th, 21st to the 23rd and 31st of the month at 09:00'],
  ['0 9 11,13,21,22,31 * *', 'On the 11th, 13th, 21st, 22nd and 31st of the month at 09:00'],
  ['0 9 2,3,4 * *', 'On the 2nd to the 4th of the month at 09:00'],
  ['0 9 1-3,10 * *', 'On the 1st to the 3rd and 10th of the month at 09:00'],
  ['0 9 */10 * *', 'On the 1st, 11th, 21st and 31st of the month at 09:00'],
  // both day fields
  ['0 9 13 * 5', 'On the 13th of the month, and also every Friday, at 09:00'],
  ['0 9 13 * 1-5', 'On the 13th of the month, and also Monday to Friday, at 09:00'],
  ['0 9 13 * 1,5', 'On the 13th of the month, and also every Monday and Friday, at 09:00'],
  ['*/30 9 13 * 5', 'On the 13th of the month, and also every Friday, at 09:00 and 09:30'],
  // months
  ['0 9 * 1,7 *', 'Every day in January and July at 09:00'],
  ['0 9 1 jan,jul *', 'On the 1st of January and July at 09:00'],
  ['0 9 * 1 1', 'Every Monday in January at 09:00'],
  ['0 9 * JAN,JUL 1-5', 'Monday to Friday in January and July at 09:00'],
  ['0 9 * 3-10 *', 'Every day from March to October at 09:00'],
  ['0 9 1 3-10 *', 'On the 1st of each month from March to October at 09:00'],
  ['0 9 * 11-2 *', ''],
  ['0 9 * 11,12,1 *', 'Every day from November to January at 09:00'],
  ['0 9 * 3-10 1-5', 'Monday to Friday from March to October at 09:00'],
  ['0 9 13 1 5', 'On the 13th of January, and also every Friday in January, at 09:00'],
  ['0 9 13 3-10 5', 'On the 13th of each month from March to October, and also every Friday from March to October, at 09:00'],
  ['*/15 * * 1 *', 'Every day in January, every 15 minutes'],
  ['0 9 31 2 *', 'On the 31st of February at 09:00'],
  // spaces
  ['  0\t9   * * *  ', 'Every day at 09:00']
];

const REFUSED = [
  '', '   ', '0 9 * *', '0 9 * * * *', '0 25 * * *', '60 * * * *', '0 9 0 * *', '0 9 32 * *', '0 9 * 13 *', '0 9 * * 8',
  '5/2 * * * *', '5-1 * * * *', '5-x * * * *', '@daily', '@hourly', '0 2 L * *', '*/0 * * * *', '*/256 * * * *', '*/-1 * * * *',
  '+5 * * * *', '1e1 * * * *', '0x5 * * * *', '5- * * * *', '-5 * * * *', ', * * * *', '1,,2 * * * *', '* * * * MONDAY', '*-5 * * * *',
  '1-2-3 * * * *', '*/5/2 * * * *', '0 9 * * 1\n', 'a'.repeat(257), '0 9 * * 999'
];

describe('cronWords', () => {
  it.each(SAMPLES)('says %j', (expression, sentence) => {
    expect(cronWords(expression)).toBe(sentence);
  });

  it.each(REFUSED)('refuses %j as the server does', (expression) => {
    expect(parseCron(expression)).toBeNull();
    expect(cronWords(expression)).toBe('');
  });

  it('never throws for a value that is not text', () => {
    expect(cronWords(undefined as unknown as string)).toBe('');
    expect(cronWords(5 as unknown as string)).toBe('');
  });

  it('works with the sets of values: a step of 1 is a star and 7 is Sunday', () => {
    expect(parseCron('*/1 */1 */1 */1 */1')).toEqual(parseCron('* * * * *'));
    expect(parseCron('0 0 * * 7')?.weekdays).toEqual([0]);
    expect(parseCron('0 0 * * 0,7')?.weekdays).toEqual([0]);
    expect(parseCron('0 0 1-31 1-12 0-7')?.days).toHaveLength(31);
    expect(parseCron('1-5,3-8 * * * *')?.minutes).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
  });

  it('accepts the longest text the server accepts', () => {
    const padded = '0 9 * * *'.padEnd(256, ' ');
    expect(cronWords(padded)).toBe('Every day at 09:00');
  });
});

describe('weekdaysWords', () => {
  it.each([
    [[1], 'Every Monday'], [[1, 2, 3, 4, 5], 'Monday to Friday'], [[0, 1, 2, 3, 4, 5, 6], 'Every day'],
    [[5, 6, 0], 'Friday to Sunday'], [[1, 3], 'Monday and Wednesday'], [[6, 1], 'Monday and Saturday']
  ])('says %j as %s', (days, sentence) => {
    expect(weekdaysWords(days)).toBe(sentence);
  });
});

// The times that the sets match on one day, worked out by hand.
const TIMES: Array<[string, string[]]> = [
  ['0 9 * * *', ['09:00']],
  ['0 0 * * *', ['00:00']],
  ['59 23 * * *', ['23:59']],
  ['30 9,12,17 * * *', ['09:30', '12:30', '17:30']],
  ['0,30 9-10 * * *', ['09:00', '09:30', '10:00', '10:30']],
  ['*/15 9-10 * * *', ['09:00', '09:15', '09:30', '09:45', '10:00', '10:15', '10:30', '10:45']],
  ['0 */6 * * *', ['00:00', '06:00', '12:00', '18:00']],
  ['5 9-11 * * *', ['09:05', '10:05', '11:05']],
  ['*/20 23 * * *', ['23:00', '23:20', '23:40']],
  ['1-5/2 8 * * *', ['08:01', '08:03', '08:05']],
  ['10 0,12 * * *', ['00:10', '12:10']],
  ['*/7 5 * * *', ['05:00', '05:07', '05:14', '05:21', '05:28', '05:35', '05:42', '05:49', '05:56']],
  ['0 22-23,0-1 * * *', ['00:00', '01:00', '22:00', '23:00']],
  ['5-50/15 7 * * *', ['07:05', '07:20', '07:35', '07:50']],
  ['0 0-22/11 * * *', ['00:00', '11:00', '22:00']]
];

describe('the times of the sets', () => {
  it.each(TIMES)('%s matches %j', (expression, times) => {
    const sets = parseCron(expression)!;
    const found = sets.hours.flatMap((h) => sets.minutes.map((m) => `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`));
    expect(found).toEqual(times);
  });

  it.each(TIMES)('%s is said with times of its own set', (expression, times) => {
    const listed = cronWords(expression).match(/\d\d:\d\d/g) ?? [];
    expect(listed.length).toBeGreaterThan(0);
    for (const time of listed) expect(times).toContain(time);
    expect(listed[0]).toBe(times[0]);
  });
});
