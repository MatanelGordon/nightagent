import { createHash } from 'node:crypto';
import { describe, expect, it } from 'vitest';
import { distances, engrave, LIP } from './engrave';

const size = 64;
// A bar from 20 to 44 in x and 24 to 40 in y.
const bar = Uint8Array.from({ length: size * size }, (_, i) => { const [x, y] = [i % size, Math.floor(i / size)]; return x >= 20 && x < 44 && y >= 24 && y < 40 ? 255 : 0; });
const at = (map: Uint8Array, x: number, y: number): number[] => [...map.slice((y * size + x) * 4, (y * size + x) * 4 + 4)];
const heightOf = ([, , b]: number[]): number => b / 254 * (1 + LIP) - 1;

describe('engrave', () => {
  it('the distance to the edge is right inside and outside', () => {
    const away = distances(bar, size), to = (x: number, y: number): number => away[y * size + x];
    expect(to(32, 30)).toBe(7); expect(to(10, 30)).toBe(-10);
    expect(Math.abs(to(17, 20) + 5)).toBeLessThan(1e-4); // 3 and 4 pixels away from the corner
  });

  it('the same icon always gives the same stone', () => {
    const [one, two] = [engrave(bar, size), engrave(bar, size)];
    expect(one).toEqual(two);
    expect(createHash('sha256').update(one).digest('hex').slice(0, 16)).toBe('cdd7c77a355119cb');
  });

  it('a groove has a floor, a raised edge, less light inside and flat stone around it', () => {
    const map = engrave(bar, size, { wobble: 0 });
    expect(heightOf(at(map, 32, 32))).toBeLessThan(-0.85); // the floor
    expect(heightOf(at(map, 32, 20))).toBeGreaterThan(0.05); // dust at the edge
    expect(at(map, 32, 32)[3]).toBeLessThan(150); expect(at(map, 2, 2)[3]).toBe(254); // shade
    expect(at(map, 2, 2).slice(0, 2)).toEqual([127, 127]);
  });

  it('the walls lean the right way: down into the groove from every side', () => {
    const map = engrave(bar, size, { wobble: 0 });
    expect(at(map, 22, 32)[0]).toBeLessThan(90); expect(at(map, 41, 32)[0]).toBeGreaterThan(164); // left wall falls to the right, right wall rises
    expect(at(map, 32, 26)[1]).toBeLessThan(90); expect(at(map, 32, 37)[1]).toBeGreaterThan(164); // upper wall falls downwards, lower wall rises
  });

  it('an empty icon leaves the stone alone', () => {
    const map = engrave(new Uint8Array(size * size), size), plain = at(map, 0, 0);
    for (let i = 0; i < map.length; i += 4) expect([...map.slice(i, i + 4)]).toEqual(plain);
  });
});
