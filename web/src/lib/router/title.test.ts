import { describe, expect, it } from 'vitest';
import { parseHash } from './index';
import { browserTitle } from './title';

describe('browserTitle', () => {
  it('names a list page by its route', () => {
    expect(browserTitle(parseHash('#runs'))).toBe('Runs · NightAgent');
    expect(browserTitle(parseHash('#settings/models'))).toBe('Settings · NightAgent');
  });

  it('names the project of its page, under Settings', () => {
    expect(browserTitle(parseHash('#project/web-shop'))).toBe('web-shop · Settings · NightAgent');
    expect(browserTitle(parseHash('#project/web%20shop'))).toBe('web shop · Settings · NightAgent');
  });

  it('names the run of a run page and of its summary', () => {
    expect(browserTitle(parseHash('#run/2026-12-21_2239'))).toBe('2026-12-21_2239 · Runs · NightAgent');
    expect(browserTitle(parseHash('#run/2026-12-21_2239/summary'))).toBe('2026-12-21_2239 · Runs · NightAgent');
  });

  it('names the step and its run on a step page, whichever tab is open', () => {
    expect(browserTitle(parseHash('#step/2026-12-21_2239/1a-budget.md'))).toBe('1a-budget.md · 2026-12-21_2239 · Runs · NightAgent');
    expect(browserTitle(parseHash('#step/2026-12-21_2239/1a%20budget.md/log'))).toBe('1a budget.md · 2026-12-21_2239 · Runs · NightAgent');
  });

  it('names the step, what is shown of it and its run in the report and page viewers', () => {
    expect(browserTitle(parseHash('#run/2026-12-21_2239/1a-budget.md/report'))).toBe('1a-budget.md · Report · 2026-12-21_2239 · Runs · NightAgent');
    expect(browserTitle(parseHash('#page/2026-12-21_2239/1a-budget.md'))).toBe('1a-budget.md · Page · 2026-12-21_2239 · Runs · NightAgent');
  });
});
