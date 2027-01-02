import { describe, expect, it } from 'vitest';
import { moments, paceOf, paces } from './timing';

describe('timing', () => {
  it('the lengths: 0.8 s, 0.5 s and 0.35 s are normal, calm is version 4, fast is shorter than normal', () => {
    expect(paceOf('normal')).toEqual({ first: 0.8, later: 0.5, close: 0.35 });
    expect(paceOf('calm')).toEqual({ first: 1.5, later: 1.5, close: 0.8 });
    for (const name of ['first', 'later', 'close'] as const) expect(paces.fast[name] < paces.normal[name] && paces.normal[name] < paces.calm[name], name).toBe(true);
  });

  it('a speed in the address is a factor on normal and goes before the step; nonsense is normal', () => {
    expect(paceOf('calm', 1)).toEqual(paces.normal);
    expect(paceOf('normal', 2).first).toBe(0.4);
    expect(paceOf('fast', 0.7).first).toBeGreaterThan(paces.normal.first);
    for (const step of [undefined, null, 'slow', 'toString']) expect(paceOf(step)).toEqual(paces.normal);
  });

  it('the moments follow each other without a gap, and the page comes in the last third of the expanding', () => {
    for (const [name, [from, to]] of Object.entries(moments)) expect(from >= 0 && from < to && to <= 1, name).toBe(true);
    const { hush, point, draw, widen, expand, clear, page } = moments;
    expect(hush[1] < point[0], 'the names are gone before the light').toBe(true);
    expect(draw[0] <= point[1] && widen[0] <= draw[1] && expand[0] === widen[1] && expand[1] === 1).toBe(true);
    expect(page[0] >= 1 - (1 - widen[0]) / 3 - 0.01 && page[1] === 1 && clear[1] > page[0], 'the page is there when the expanding ends, with no empty moment').toBe(true);
  });
});
