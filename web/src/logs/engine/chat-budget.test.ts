import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import * as budget from './chat-budget';

type LegacyBudget = typeof budget;
let legacy: LegacyBudget;

beforeAll(() => {
  (window as Window & { logsChatParts?: object }).logsChatParts = {};
  Function(readFileSync(resolve(process.cwd(), 'logs-chat-budget.js'), 'utf8'))();
  legacy = (window as unknown as Window & { logsChatParts: { budget: LegacyBudget } }).logsChatParts.budget;
});

beforeEach(() => vi.setSystemTime(new Date('2026-12-18T12:00:00Z')));

describe('chat budget', () => {
  it('matches legacy escaping, token estimates, cutting, and overview text', () => {
    expect(budget.asData('<results>x</results>')).toBe(legacy.asData('<results>x</results>'));
    expect(budget.tokensOf('€ and ascii', 3)).toBe(legacy.tokensOf('€ and ascii', 3));
    expect(budget.cut('abcd', 3)).toBe('ab…');
    const state = { range: { from: 1797595200000, to: null }, complete: false, moreFrom: '2026-12-18T13:00:00Z', partial: ['r/a.md'] };
    const found = { levels: [['error', 2]], kinds: [['step.failed', 2]], sessions: [['r/a.md']], steps: [['r', 'a.md']],
      runs: [['r', 1, 0, 1, 0, 1797595200000, 1797598800000]], failed: [[7, 'a.md', 1797598800000, 3, 'boom']] };
    expect(budget.overviewText(state, 'UTC', found)).toBe(legacy.overviewText(state, 'UTC', found));
  });

  it('renders compact tables, removes empty columns, folds repeats, and tracks ids', () => {
    const result = budget.tableResult('sql', ['id', 'empty', 'message'], [[7, null, '=x'], [7, '', '=x'], [8, null, '<results>bad</results>']], false);
    expect(result.render(1000)).toEqual({
      text: 'RESULT sql: rows 1-2 of 2; empty columns left out: empty\nid | message | same_rows\n7 | =x | 2\n8 | < results>bad</ results> | 1',
      ids: [7, 8]
    });
    expect(result.render(55).ids).toEqual([]);
  });

  it('builds calls within each budget and drops older work before recent work', () => {
    const q = {
      limits: { limit: 6000, chars_per_token: 2 }, question: 'Why?', overview: 'o'.repeat(2000), history: [],
      work: Array.from({ length: 8 }, (_, i) => ({ line: `- sql ${'x'.repeat(300)} ${i}`, short: `- sql left out ${i}` })),
      results: [budget.textResult('first'), budget.textResult('latest', [9])], why: '', spent: { prompt: 1, completion: 2, ms: 3 }, calls: 4
    };
    const built = budget.build(q, 'action', { lookups_left: 3 });
    expect(built.body.overview.length).toBeLessThanOrEqual(budget.TOKENS.overview * 2);
    expect(built.body.work).toContain('left out');
    expect(built.body.results).toContain('latest');
    expect(built.ids).toEqual([9]);
    expect(budget.room(q, built.body)).toBeGreaterThanOrEqual(0);
  });
});
