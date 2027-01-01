// What can be tuned without touching the scene. The address can change each of them for one visit, for example
//   ?sun=-0.9,0.3,0.3&carve=1.6&size=1.15
import type { MoonOptions, Tuning } from '../contracts';
import { paceOf } from '../ui/timing';
import { levels } from './palette';
import { TURN_FIVE } from './spin';

export const sunlights: Record<MoonOptions['light'], [number, number, number]> = { side: [-0.86, 0.36, 0.3], normal: [-0.66, 0.42, 0.68], front: [-0.45, 0.4, 0.95] };
export const carvings: Record<MoonOptions['carve'], number> = { soft: 0.6, normal: 1, deep: 1.5 };

// without: names whose value in the address no longer counts, because the panel changed them after that.
// The base app has four or five moons, so the turn is always that of five; the address no longer picks a set.
export function readTuning(search: string, { carve = 'normal', light = 'normal', speed, colour }: Partial<MoonOptions> = {}, without: string[] = []): Tuning {
  const asked = new URLSearchParams(search), turn = TURN_FIVE;
  without.forEach((name) => asked.delete(name));
  const number = (name: string, usual: number, low: number, high: number): number => { const value = parseFloat(asked.get(name) ?? ''); return Number.isFinite(value) ? Math.max(low, Math.min(high, value)) : usual; };
  const sun = (asked.get('sun') ?? '').split(',').map(Number);
  const picked = asked.get('colour') ?? '';
  const from = number('from', turn.from, 1, Math.PI);
  return {
    sun: sun.length === 3 && sun.every(Number.isFinite) && sun.some(Boolean) ? sun as [number, number, number] : sunlights[light] ?? sunlights.normal, // where the one sun stands: right, up, towards you
    colour: Object.hasOwn(levels, picked) ? { 1: picked, 2: picked, 3: picked } as Tuning['colour'] : colour ?? {}, // off, soft or full for each look; a look without one has its usual step
    power: number('power', 1, 0.2, 3),        // strength of the sun, times what the look has
    fill: number('fill', 1, 0, 4),            // earthshine: the light on the night side, times what the look has
    carve: number('carve', carvings[carve] ?? 1, 0, 3), // depth of the engraving
    size: number('size', 1, 0.7, 1.4),        // of the little moons
    pace: paceOf(speed, number('speed', NaN, 0.25, 4) || null), // the seconds of the transmission; speed=1.5 is faster than usual, 0.7 slower
    shadows: number('shadows', 1, 0, 1),      // shadows of the little moons on the big one, and its shadow on them
    turn: { from, to: Math.min(number('to', turn.to, 0, 2.6), from - 0.3), over: number('over', turn.over, 0, 0.3) }
  };
}
