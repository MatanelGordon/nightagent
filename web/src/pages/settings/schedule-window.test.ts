import { describe, expect, it } from 'vitest';
import { dayPresets, dayRuns, daysSummary, daysValue, durationText, minutesOf, otherEntries, pickedDays, stopWindow, timeFromInput, timeInputValue, weekdays } from './schedule-window';

describe('stopWindow', () => {
  it('marks a stop earlier than the start as the next day', () => {
    expect(stopWindow('17:00', '07:30')).toMatchObject({ nextDay: true, same: false, minutes: 14 * 60 + 30, stop: '07:30', text: 'Stops the next day at 07:30 · Working hours last 14h 30m' });
    expect(stopWindow('10:00', '07:30')).toMatchObject({ nextDay: true, minutes: 21 * 60 + 30 });
  });

  it('marks a stop later than the start as the same day', () => {
    expect(stopWindow('10:00', '12:00')).toMatchObject({ nextDay: false, same: false, minutes: 120, text: 'Stops the same day at 12:00 · Working hours last 2h' });
  });

  it('treats the same minute as 24 hours with no +1', () => {
    expect(stopWindow('07:30', '07:30')).toMatchObject({ nextDay: false, same: true, minutes: 0, text: 'Same minute as Start, so working hours last 24 hours' });
  });

  it('handles midnight and the last minute of the day', () => {
    expect(stopWindow('10:00', '00:00')).toMatchObject({ nextDay: true, minutes: 14 * 60 });
    expect(stopWindow('00:00', '23:59')).toMatchObject({ nextDay: false, minutes: 23 * 60 + 59, text: 'Stops the same day at 23:59 · Working hours last 23h 59m' });
    expect(stopWindow('23:59', '00:00')).toMatchObject({ nextDay: true, minutes: 1, text: 'Stops the next day at 00:00 · Working hours last 1m' });
    expect(stopWindow('00:00', '00:00')).toMatchObject({ same: true });
  });

  it('accepts a one-digit hour like the server and shows two digits', () => {
    expect(stopWindow('17:00', '7:30')).toMatchObject({ nextDay: true, stop: '07:30' });
  });

  it('gives nothing while a time is not a valid 24-hour time', () => {
    for (const bad of ['', '24:00', '12:60', '7', '07:3', '07:300', '7:30pm', ' 07:30', undefined, null, 730]) {
      expect(stopWindow('17:00', bad)).toBeNull();
      expect(stopWindow(bad, '07:30')).toBeNull();
    }
    expect(minutesOf('23:59')).toBe(1439);
  });

  it('writes lengths plainly', () => {
    expect([0, 1, 59, 60, 61, 870].map(durationText)).toEqual(['0m', '1m', '59m', '1h', '1h 1m', '14h 30m']);
  });
});

describe('time input helpers', () => {
  it('words a window without a length, for the cutoff', () => {
    expect(stopWindow('17:00', '06:00', { verb: 'Gives up', length: false })?.text).toBe('Gives up the next day at 06:00');
    expect(stopWindow('10:00', '10:00', { length: false })?.text).toBe('Same minute as Start');
  });

  it('pads the hour for the input and cuts seconds that a browser adds', () => {
    expect(timeInputValue('7:30')).toBe('07:30');
    expect(timeInputValue('')).toBe('');
    expect(timeInputValue('nonsense')).toBe('nonsense');
    expect(timeFromInput('08:15:00')).toBe('08:15');
    expect(timeFromInput('08:15')).toBe('08:15');
    expect(timeFromInput('')).toBe('');
  });
});

describe('weekday picks', () => {
  it('reads the saved names in calendar order and keeps what is not a weekday apart', () => {
    expect(pickedDays(['Friday', 'Sunday', 'Monday'])).toEqual(['Sunday', 'Monday', 'Friday']);
    expect(pickedDays(['monday', 'Mon', 'Funday'])).toEqual([]);
    expect(otherEntries(['monday', 'Sunday', 3])).toEqual(['monday', 3]);
    expect(pickedDays(undefined)).toEqual([]);
  });

  it('builds the saved value from English full names in calendar order', () => {
    expect(daysValue(['Saturday', 'Monday', 'Sunday'])).toEqual(['Sunday', 'Monday', 'Saturday']);
    expect(daysValue([])).toEqual([]);
    expect(daysValue(['Monday'], ['x'])).toEqual(['Monday', 'x']);
  });

  it('has presets that match the plain names', () => {
    const byId = Object.fromEntries(dayPresets.map((preset) => [preset.id, preset]));
    expect(dayPresets.map((preset) => preset.label)).toEqual(['Every day', 'Sun-Thu', 'Weekdays', 'Weekend']);
    expect(byId.every.days).toEqual([...weekdays]);
    expect(byId['sun-thu'].days).toEqual(['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday']);
    expect(byId.weekdays.days).toEqual(['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday']);
    expect(byId.weekend.days).toEqual(['Sunday', 'Saturday']);
  });

  it('finds the runs of days that follow each other, also over the end of the week', () => {
    expect(dayRuns([])).toEqual([]);
    expect(dayRuns([...weekdays])).toEqual([[...weekdays]]);
    expect(dayRuns(['Monday'])).toEqual([['Monday']]);
    expect(dayRuns(['Sunday', 'Saturday'])).toEqual([['Saturday', 'Sunday']]);
    expect(dayRuns(['Sunday', 'Monday', 'Wednesday', 'Saturday'])).toEqual([['Wednesday'], ['Saturday', 'Sunday', 'Monday']]);
    expect(dayRuns(['Sunday', 'Tuesday', 'Wednesday', 'Thursday'])).toEqual([['Sunday'], ['Tuesday', 'Wednesday', 'Thursday']]);
  });

  it('summarises the days', () => {
    expect(daysSummary([])).toBe('Never: no working hours');
    expect(daysSummary([...weekdays])).toBe('Every day');
    expect(daysSummary(weekdays.slice(0, 5))).toBe('Sun-Thu');
    expect(daysSummary(weekdays.slice(1, 6))).toBe('Mon-Fri');
    expect(daysSummary(['Monday'])).toBe('Mon');
    expect(daysSummary(['Sunday', 'Monday'])).toBe('Sun, Mon');
    expect(daysSummary(['Sunday', 'Saturday'])).toBe('Sat, Sun');
    expect(daysSummary(['Sunday', 'Friday', 'Saturday'])).toBe('Fri-Sun');
    expect(daysSummary(['Monday', 'Wednesday', 'Friday'])).toBe('Mon, Wed, Fri');
    expect(daysSummary(['Sunday', 'Tuesday', 'Wednesday', 'Thursday'])).toBe('Sun, Tue-Thu');
  });
});
