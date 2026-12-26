import { describe, expect, it } from 'vitest';
import { duration } from '../../lib/format';
import { dayRuns, daysSummary, daysValue, minutesOf, otherEntries, pickedDays, timeOf, weekdays } from './schedule-window';

describe('a time of day', () => {
  it('reads what somebody types as HH:MM', () => {
    const typed: Record<string, string> = {
      '1830': '18:30', '18:30': '18:30', '18.30': '18:30', '7': '07:00', '730': '07:30', '0730': '07:30', '7:05': '07:05', '0': '00:00', '23:59': '23:59',
      '6:30 pm': '18:30', '6:30pm': '18:30', '6 PM': '18:00', '12am': '00:00', '12:15 a.m.': '00:15', '12 pm': '12:00', '7a': '07:00', ' 18:30 ': '18:30'
    };
    for (const [text, time] of Object.entries(typed)) expect(timeOf(text), text).toBe(time);
  });

  it('is nothing for what is not a time', () => {
    for (const text of ['', ' ', '24:00', '25:00', '12:60', '1860', '13 pm', '0 am', '18:3', '18:300', '6:30 xm', 'noon', '-1', '18:30-07:30']) expect(timeOf(text), text).toBeNull();
  });

  it('counts the minutes of a time as the service writes it, and of nothing else', () => {
    expect(minutesOf('23:59')).toBe(1439);
    expect(minutesOf('7:30')).toBe(450);
    for (const bad of ['', '24:00', '12:60', '7', '07:3', '07:300', '7:30pm', ' 07:30', undefined, null, 730]) expect(minutesOf(bad)).toBeNull();
  });

  it('writes lengths plainly', () => {
    expect([0, 1, 59, 60, 61, 870].map(minutes => duration(minutes * 60_000))).toEqual(['0 s', '1 m', '59 m', '1 h', '1 h 01 m', '14 h 30 m']);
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
