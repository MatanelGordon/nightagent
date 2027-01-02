import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { rowText, rowsText } from '../../lib/runs/hours';
import {
  formatWindow, lengthText, maxRows, nextRow, parseWindow, rowFromSimple, rowProblem, rowsInForce, simpleFromRow, stretchesText, weekBars, windowsOf, type Row
} from './hours-windows';
import { weekdays } from './schedule-window';

type Written = { text: string; row?: string; days?: string[]; start?: string; stop?: string; words?: string; error?: string };
type SimpleSaid = { days: string[]; start: string; stop_after: string; row: string; words: string };
// The Go tests read the same file.
const shared: { rows: Written[]; simple: SimpleSaid[] } = JSON.parse(readFileSync(resolve(process.cwd(), '../testdata/schedule-windows.json'), 'utf8'));
const written = shared.rows;
const readable = written.filter((item) => item.row !== undefined);

const rows = (...texts: string[]): Row[] => texts.map(parseWindow);
const owner = rows('Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00');
// at is a minute of the week: the day, Sunday as 0, and the time.
const at = (day: number, hours: number, minutes = 0) => (day * 24 + hours) * 60 + minutes;

describe('a row of working hours as text', () => {
  it('has rows to read and rows that only Go refuses in the shared file', () => {
    expect(readable.length).toBeGreaterThan(10);
    expect(written.length).toBeGreaterThan(readable.length);
  });

  it.each(readable)('reads “$text” as NightAgent stores and says it', ({ text, row, days, start, stop, words }) => {
    const read = parseWindow(text);
    expect(read).toEqual({ days, start, stop });
    expect(formatWindow(read)).toBe(row);
    expect(rowText(row ?? '')).toBe(words);
  });

  it('never refuses: what it cannot read is empty, and an unfinished row keeps its gap', () => {
    expect(parseWindow('Sun-Thu')).toEqual({ days: [], start: '', stop: '' });
    expect(parseWindow('Sunn 25:00-07:30')).toEqual({ days: [], start: '', stop: '07:30' });
    expect(parseWindow('Mon-Funday 18:30-07:60')).toEqual({ days: [], start: '18:30', stop: '' });
    expect(parseWindow('Mon-Tue-Wed 18:30-07:30').days).toEqual([]);
    // Go skips an empty part between commas, so the page does too.
    expect(parseWindow('Mon,,Wed, 18:30-07:30').days).toEqual(['Monday', 'Wednesday']);
    expect(formatWindow({ days: [], start: '18:30', stop: '07:30' })).toBe(' 18:30-07:30');
    expect(formatWindow({ days: weekdays.slice(0, 5), start: '', stop: '07:30' })).toBe('Sun-Thu -07:30');
    for (const row of [{ days: [], start: '18:30', stop: '07:30' }, { days: weekdays.slice(0, 5), start: '', stop: '' }, { days: [], start: '', stop: '' }]) {
      expect(parseWindow(formatWindow(row))).toEqual(row);
    }
  });

  it('joins rows in words with a comma', () => {
    expect(rowsText(['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'])).toBe('Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00');
    expect(rowsText(['Fri-Sat 09:00-09:00'])).toBe('Fri–Sat 24 hours from 09:00');
    expect(rowsText([])).toBe('');
  });

  it('takes the rows of a schedule, and none from one without them', () => {
    expect(windowsOf({ windows: ['Sun-Thu 18:30-07:30'] })).toEqual(['Sun-Thu 18:30-07:30']);
    expect(windowsOf({ windows: [] })).toEqual([]);
    expect(windowsOf({ days: ['Monday'] })).toEqual([]);
    expect(windowsOf(undefined)).toEqual([]);
  });
});

describe('Simple and a row', () => {
  const simple = { days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'], start: '17:00', stop_after: '07:30', windows: [] };

  it('makes the one row that says what Simple says', () => {
    expect(formatWindow(rowFromSimple(simple))).toBe('Sun-Thu 17:00-07:30');
    expect(formatWindow(rowFromSimple({ ...simple, days: ['Saturday', 'Friday'], start: '9:00', stop_after: '' }))).toBe('Fri-Sat 09:00-09:00');
    expect(rowFromSimple({ days: [], start: '', stop_after: '' })).toEqual({ days: [], start: '', stop: '' });
  });

  it.each(shared.simple)('says Simple as the row “$row”, as the status does', ({ row, words, ...said }) => {
    expect(rowsInForce({ ...said, windows: [] })).toEqual([row]);
    expect(rowsText(rowsInForce(said))).toBe(words);
  });

  it('has the rows in force: the rows while there are any, else Simple as its row, and none without a weekday', () => {
    expect(shared.simple.length).toBeGreaterThan(2);
    expect(rowsInForce({ ...simple, windows: ['Fri-Sat 00:00-23:00'] })).toEqual(['Fri-Sat 00:00-23:00']);
    expect(rowsInForce(simple)).toEqual(['Sun-Thu 17:00-07:30']);
    expect(rowsInForce({ ...simple, days: [] })).toEqual([]);
    expect(rowsInForce(undefined)).toEqual([]);
  });

  it('changes no key of Simple when it says the row already, also with an empty stop', () => {
    expect(simpleFromRow(simple, rowFromSimple(simple))).toEqual([]);
    expect(simpleFromRow({ ...simple, days: ['Thursday', 'Sunday', 'Monday', 'Tuesday', 'Wednesday'] }, rowFromSimple(simple))).toEqual([]);
    const allDay = { ...simple, stop_after: '' };
    expect(simpleFromRow(allDay, rowFromSimple(allDay))).toEqual([]);
    expect(simpleFromRow(allDay, parseWindow('Sun-Thu 17:00-17:00'))).toEqual([]);
  });

  it('changes only the keys of Simple that say something else', () => {
    expect(simpleFromRow(simple, parseWindow('Sun-Thu 18:30-07:30'))).toEqual([['schedule.start', '18:30']]);
    expect(simpleFromRow(simple, parseWindow('Fri-Sat 00:00-23:00'))).toEqual([
      ['schedule.days', ['Friday', 'Saturday']], ['schedule.start', '00:00'], ['schedule.stop_after', '23:00']
    ]);
    // 24 hours from another start: the empty stop still says it.
    expect(simpleFromRow({ ...simple, stop_after: '' }, parseWindow('Sun-Thu 09:00-09:00'))).toEqual([['schedule.start', '09:00']]);
    expect(simpleFromRow(simple, parseWindow('Sun-Thu 17:00-17:00'))).toEqual([['schedule.stop_after', '17:00']]);
  });

  it('starts a new row with the days no row has and the times of the last row', () => {
    expect(nextRow(rows('Sun-Thu 18:30-07:30'))).toEqual({ days: ['Friday', 'Saturday'], start: '18:30', stop: '07:30' });
    expect(nextRow(rows('Mon 08:00-10:00', 'Wed,Sat-Sun 14:00-16:00'))).toEqual({ days: ['Tuesday', 'Thursday', 'Friday'], start: '14:00', stop: '16:00' });
    expect(nextRow(owner)).toEqual({ days: [], start: '00:00', stop: '23:00' });
    expect(maxRows).toBe(14);
  });
});

describe('the week of the rows', () => {
  it('runs Thursday night into Friday and opens Monday morning from Sunday’s row', () => {
    expect(weekBars(owner)).toEqual([
      [at(0, 18, 30), at(1, 7, 30)], [at(1, 18, 30), at(2, 7, 30)], [at(2, 18, 30), at(3, 7, 30)], [at(3, 18, 30), at(4, 7, 30)],
      [at(4, 18, 30), at(5, 23)], [at(6, 0), at(6, 23)]
    ]);
    expect(stretchesText(owner)).toBe(
      'Open: Sun 18:30 to Mon 07:30; Mon 18:30 to Tue 07:30; Tue 18:30 to Wed 07:30; Wed 18:30 to Thu 07:30; Thu 18:30 to Fri 23:00; Sat 00:00 to 23:00.'
    );
  });

  it('runs a row of Saturday over the end of the week into Sunday', () => {
    const night = rows('Sat 22:00-06:00');
    expect(weekBars(night)).toEqual([[0, at(0, 6)], [at(6, 22), at(7, 0)]]);
    expect(stretchesText(night)).toBe('Open: Sat 22:00 to Sun 06:00.');
    // Sunday morning joins what Saturday night left open.
    expect(stretchesText(rows('Sun 05:00-09:00', 'Sat 22:00-06:00', 'Wed 10:00-12:00'))).toBe('Open: Wed 10:00 to 12:00; Sat 22:00 to Sun 09:00.');
  });

  it('joins rows that touch or overlap and keeps apart those that do not', () => {
    expect(stretchesText(rows('Mon 08:00-12:00', 'Mon 12:00-18:00'))).toBe('Open: Mon 08:00 to 18:00.');
    expect(stretchesText(rows('Mon 00:00-23:00', 'Mon 10:00-12:00'))).toBe('Open: Mon 00:00 to 23:00.');
    expect(stretchesText(rows('Mon 08:00-10:00', 'Mon 14:00-16:00'))).toBe('Open: Mon 08:00 to 10:00; Mon 14:00 to 16:00.');
    expect(weekBars(rows('Mon 14:00-16:00', 'Mon 08:00-10:00'))).toEqual([[at(1, 8), at(1, 10)], [at(1, 14), at(1, 16)]]);
    expect(stretchesText(rows('Fri-Sat 09:00-09:00'))).toBe('Open: Fri 09:00 to Sun 09:00.');
    expect(stretchesText(rows('Mon 20:00-00:00'))).toBe('Open: Mon 20:00 to Tue 00:00.');
  });

  it('says when the whole week is open, also from rows that only touch', () => {
    const whole = [[0, at(7, 0)]];
    expect(weekBars(rows('Every day 09:00-09:00'))).toEqual(whole);
    expect(stretchesText(rows('Every day 09:00-09:00'))).toBe('Open all week.');
    const touching = rows('Mon-Fri 06:00-18:00', 'Mon-Fri 18:00-06:00', 'Sat-Sun 06:00-06:00');
    expect(weekBars(touching)).toEqual(whole);
    expect(stretchesText(touching)).toBe('Open all week.');
    // One minute is closed, so the week is one stretch that ends on the day it began.
    expect(stretchesText(rows('Mon-Sat 09:00-09:00', 'Sun 09:00-08:59'))).toBe('Open: Mon 09:00 to Mon 08:59.');
  });

  it('is never open without a finished row', () => {
    expect(weekBars([])).toEqual([]);
    expect(stretchesText([])).toBe('Never open.');
    const unfinished: Row[] = [{ days: [], start: '18:30', stop: '07:30' }, { days: ['Monday'], start: '', stop: '07:30' }, { days: ['Monday'], start: '18:30', stop: '' }];
    expect(weekBars(unfinished)).toEqual([]);
    expect(stretchesText(unfinished)).toBe('Never open.');
    expect(stretchesText([...unfinished, ...rows('Tue 07:00-08:00')])).toBe('Open: Tue 07:00 to 08:00.');
  });
});

describe('how long a row is open', () => {
  it('says the hours, and that they end on the next day', () => {
    expect(rows('Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00', 'Mon 17:00-07:30', 'Mon 09:00-09:00', 'Mon 20:00-00:00', 'Mon 08:00-08:45').map(lengthText))
      .toEqual(['13 h, to the next day', '23 h', '14 h 30 m, to the next day', '24 h', '4 h, to the next day', '45 m']);
  });

  it('says nothing while a time is missing', () => {
    expect([{ days: [], start: '', stop: '07:30' }, { days: [], start: '18:30', stop: '' }].map(lengthText)).toEqual(['', '']);
  });
});

describe('what Save said about a row', () => {
  it.each([
    ['schedule.windows: row 2: pick at least one day', 1, 'Pick at least one day.'],
    ['schedule.windows: row 1: pick a start time', 0, 'Pick a start time.'],
    ['schedule.windows: row 14: "25:00" is not a time such as 07:30', 13, '“25:00” is not a time such as 07:30.'],
    ['schedule.windows: row 3: write it as days and hours, such as "Sun-Thu 18:30-07:30"', 2, 'Write it as days and hours, such as “Sun-Thu 18:30-07:30”.'],
    ['schedule.windows: at most 14 rows', -1, 'At most 14 rows.'],
    ['The settings file could not be written.', -1, 'The settings file could not be written.']
  ])('turns “%s” into the row and a sentence', (error, row, text) => {
    expect(rowProblem(error)).toEqual({ row, text });
  });

  it('is nothing without an error', () => {
    expect(rowProblem('')).toBeNull();
  });

  it('says every reason of the shared file as a sentence', () => {
    for (const { error } of written.filter((item) => item.error)) {
      const text = rowProblem(`schedule.windows: row 1: ${error}`)?.text ?? '';
      expect(text, error).toMatch(/^[A-Z“].*\.$/);
      expect(text, error).not.toContain('"');
    }
  });
});
