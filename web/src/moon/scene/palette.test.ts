import { describe, expect, it } from 'vitest';
import type { ColourLevel, LookID, MoonPageID, Stone } from '../contracts';
import { brightness, levelOf, levels, linear, stoneOf, stones, tintOf } from './palette';

// The stones of the moons, as the registry gives them: the four of the base app are the first four of five.
const five: { id: MoonPageID; stone: Stone }[] = [
  { id: 'runs', stone: 'ice' }, { id: 'history', stone: 'moss' }, { id: 'schedules', stone: 'sand' }, { id: 'logs', stone: 'ember' }, { id: 'projects', stone: 'amethyst' }
];
const sets = { 4: five.slice(0, 4), 5: five };
const ids = Object.keys(stones) as Stone[];

// Full colour blindness after Machado, Oliveira and Fernandes (2009), on linear RGB.
const sights = {
  usual: [[1, 0, 0], [0, 1, 0], [0, 0, 1]],
  protanopia: [[0.152286, 1.052583, -0.204868], [0.114503, 0.786281, 0.099216], [-0.003882, -0.048116, 1.051998]],
  deuteranopia: [[0.367322, 0.860646, -0.227968], [0.280085, 0.672501, 0.047413], [-0.01182, 0.04294, 0.968881]],
  tritanopia: [[1.255528, -0.076749, -0.178779], [-0.078411, 0.930809, 0.147602], [0.004733, 0.691367, 0.3039]]
};
type Sight = keyof typeof sights;
const limits = { full: { usual: 15, blind: 11 }, soft: { usual: 9, blind: 8 } };

// OKLab, times 100: equal steps look about equally large.
function oklab([r, g, b]: number[]): number[] {
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b), m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b), s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s].map((v) => v * 100);
}
const seen = (hex: string, sight: Sight): number[] => oklab(sights[sight].map((row) => Math.max(0, Math.min(1, row.reduce((sum, v, i) => sum + v * linear(hex)[i], 0)))));
const apart = (one: string, two: string, sight: Sight): number => Math.hypot(...seen(one, sight).map((v, i) => v - seen(two, sight)[i]));
function nearest(colours: Record<string, string>, sight: Sight) {
  const names = Object.keys(colours);
  return names.flatMap((one, at) => names.slice(at + 1).map((two) => ({ one, two, distance: apart(colours[one], colours[two], sight) }))).sort((a, b) => a.distance - b.distance)[0];
}
const paletteAt = (level: ColourLevel, count: 4 | 5): Record<string, string> => Object.fromEntries(sets[count].map(({ id, stone }) => [id, stoneOf(stone, level)]));

describe('palette', () => {
  it('each moon has a stone of its own, and every stone is used', () => {
    for (const count of [4, 5] as const) expect(new Set(sets[count].map(({ stone }) => stone)).size).toBe(count);
    expect(Object.keys(stones).sort()).toEqual([...new Set(five.map(({ stone }) => stone))].sort());
    for (const level of ['soft', 'full'] as const) for (const count of [4, 5] as const) expect(new Set(Object.values(paletteAt(level, count))).size, level).toBe(count);
    expect(stoneOf('moss', 'full')).toBe(stones.moss);
  });

  it('the moons can be told apart, also with each common kind of colour blindness, four as well as five', () => {
    for (const count of [4, 5] as const) for (const level of ['soft', 'full'] as const) for (const sight of Object.keys(sights) as Sight[]) {
      const { one, two, distance } = nearest(paletteAt(level, count), sight), limit = limits[level][sight === 'usual' ? 'usual' : 'blind'];
      expect(distance >= limit, `${count}, ${level}, ${sight}: ${one} and ${two} are ${distance.toFixed(1)} apart, under ${limit}`).toBe(true);
    }
  });

  it('the simulation itself: red and green of one brightness become alike for protanopia and deuteranopia, grey stays grey', () => {
    const pair = { red: '#b06a5a', green: '#7f8040' };
    expect(nearest(pair, 'deuteranopia').distance).toBeLessThan(nearest(pair, 'usual').distance / 2);
    for (const matrix of Object.values(sights)) for (const row of matrix) expect(Math.abs(row[0] + row[1] + row[2] - 1)).toBeLessThan(1e-5);
  });

  // People who do not see the hues tell these stones apart by their brightness, so it cannot be the same for all. It has a limit.
  it('no moon dominates: the brightness stays within a third of the scale, and soft keeps it', () => {
    const light = ids.map((id) => seen(stones[id], 'usual')[0]);
    expect(Math.max(...light) - Math.min(...light), `${Math.min(...light)} to ${Math.max(...light)}`).toBeLessThan(33);
    for (const id of ids) {
      expect(Math.abs(brightness(linear(stoneOf(id, 'soft'))) - brightness(linear(stones[id]))), id).toBeLessThan(0.01);
      expect(new Set(tintOf(id, 'off').map((v) => v.toFixed(6))).size, `${id} is grey without colour`).toBe(1);
    }
  });

  // The names and the lines under them: the checks of the prototype's contrast script for the stones, against the frozen night tokens
  // (tokens.css: ink-950, ink-900, fg, muted). The capsule is .word::before of the home: ink-950 at 84 % over the stone.
  it('the names and the lines under them pass the contrast limits', () => {
    const token = { 'ink-950': '#05070f', 'ink-900': '#080c18', fg: '#e9effc', muted: '#aab7d8' };
    const rgb = (hex: string): number[] => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16));
    const light = (c: number[]): number => c.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
    const ratio = (a: number[], b: number[]): number => { const [hi, lo] = [light(a), light(b)].sort((x, y) => y - x); return (hi + 0.05) / (lo + 0.05); };
    const night = rgb(token['ink-950']), capsule = 0.84;
    for (const id of ids) {
      const capsuled = night.map((v, i) => v * capsule + rgb(stones[id])[i] * (1 - capsule));
      expect(ratio(rgb(token.muted), capsuled), `${id}: name`).toBeGreaterThanOrEqual(4.5);
      expect(ratio(rgb(token.fg), capsuled), `${id}: name in front`).toBeGreaterThanOrEqual(4.5);
      expect(ratio(rgb(stones[id]), night), `${id}: line under the name`).toBeGreaterThanOrEqual(3);
      expect(ratio(rgb(stones[id]), rgb(token['ink-900'])), `${id}: line under the title`).toBeGreaterThanOrEqual(3);
    }
  });

  it('a look has its usual colours until somebody chooses, and nonsense chooses nothing', () => {
    expect(([1, 2, 3] as LookID[]).map((look) => levelOf(undefined, look))).toEqual(['soft', 'full', 'soft']);
    expect(levelOf('off', 2)).toBe('off'); expect(levelOf('pink', 2)).toBe('full'); expect(levelOf('toString', 1)).toBe('soft');
    expect(Object.keys(levels)).toEqual(['off', 'soft', 'full']);
  });
});
