import { describe, expect, it } from 'vitest';
import { virtualWindowTop } from './virtualizer';

describe('Logs list virtualizer', () => {
  const rowHeight = 36;
  const height = 4_000_000;
  const viewportHeight = 432;
  const scrollTop = height - viewportHeight;

  it('keeps the last row of a long list exactly inside the bottom edge', () => {
    const count = 200_000;
    const rendered = 42;
    const renderedHeight = rendered * rowHeight - 3.5;
    const first = count - rendered;
    const place = count - viewportHeight / rowHeight;
    const top = virtualWindowTop({ count, first, rendered, renderedHeight, rowHeight, scrollTop, viewportHeight, place });
    expect(top + renderedHeight).toBe(height);
  });

  it('leaves one row of space when the rendered window ends one before the list', () => {
    const count = 200_000;
    const rendered = 41;
    const first = count - rendered - 1;
    const place = count - viewportHeight / rowHeight;
    const top = virtualWindowTop({ count, first, rendered, rowHeight, scrollTop, viewportHeight, place });
    expect(top + rendered * rowHeight).toBe(height - rowHeight);
  });

  it('starts at the origin when every row is rendered, also if the list is less than a row taller than its box', () => {
    const list = { count: 16, first: 0, rendered: 16, rowHeight, viewportHeight: 544 };
    expect(virtualWindowTop({ ...list, scrollTop: 0, place: 0 })).toBe(0);
    expect(virtualWindowTop({ ...list, scrollTop: 32, place: 32 / rowHeight })).toBe(0);
  });

  it('returns the origin for an empty list and a single row', () => {
    expect(virtualWindowTop({ count: 0, first: 0, rendered: 0, rowHeight, scrollTop: 0, viewportHeight, place: 0 })).toBe(0);
    expect(virtualWindowTop({ count: 1, first: 0, rendered: 1, rowHeight, scrollTop: 0, viewportHeight, place: 0 })).toBe(0);
  });
});
