import { describe, expect, it } from 'vitest';
import type { Turn } from '../contracts';
import { createOrbit, TAU } from './orbit';
import { HOVER, hoverStep, settle, spinAt, spinOf, TURN, TURN_FIVE } from './spin';

const near = (a: number, b: number, by: number, what: string): void => { if (!(Math.abs(a - b) <= by)) expect.fail(`${what}: ${a} and ${b}`); };
const ok = (value: boolean, message?: string): void => { if (!value) expect.fail(message ?? 'not true'); };

describe('spin', () => {
  it('the plain side looks at you behind the big moon, the icon in front', () => {
    for (const angle of [Math.PI, -Math.PI, 2.3, -2.3]) near(spinAt(angle), Math.PI, 1e-9, `behind, ${angle}`);
    for (const angle of [0, 0.3, -0.3, TURN.to, -TURN.to]) near(spinAt(angle), 0, 1e-9, `in front, ${angle}`);
  });

  const turns: [string, Turn][] = [['eight', TURN], ['five', TURN_FIVE]];
  for (const [name, turn] of turns) it(`the turn is a smooth function of the place, also where the angle starts again: ${name} moons`, () => {
    const step = TAU / 20000;
    let steepest = 0, bend = 0;
    for (let angle = -7; angle < 7; angle += step) {
      const [a, b, c] = [spinAt(angle - step, turn), spinAt(angle, turn), spinAt(angle + step, turn)];
      steepest = Math.max(steepest, Math.abs(c - b) / step); bend = Math.max(bend, Math.abs(a - 2 * b + c) / step / step);
    }
    ok(steepest < 7, `${steepest} rad for each rad`);
    ok(bend < 40, `${bend}: a kink`);
    for (const by of [1e-6, 1e-3, 0.1]) near(spinAt(Math.PI - by, turn), spinAt(Math.PI + by, turn), 1e-9, 'the seam');
  });

  it('with one of five in front, its neighbours show the icon in full and the two behind are plain', () => {
    const ids = ['a', 'b', 'c', 'd', 'e'], orbit = createOrbit(ids.map((id, index) => ({ id, ring: index % 2 })));
    for (const front of ids) {
      orbit.pose(front, 0);
      const spins = ids.map((id) => spinAt(orbit.angle(id), TURN_FIVE));
      expect(spins.filter((spin) => Math.abs(spin) < 1e-9).length, `${front}: ${spins}`).toBe(3);
      expect(spins.filter((spin) => Math.abs(spin - Math.PI) < 1e-9).length, `${front}: ${spins}`).toBe(2);
    }
  });

  it('with one of four in front, the one behind is plain and both neighbours are turned alike, a little past the icon', () => {
    const ids = ['a', 'b', 'c', 'd'], orbit = createOrbit(ids.map((id, index) => ({ id, ring: index % 2 })));
    for (const front of ids) {
      orbit.pose(front, 0);
      const by = (id: string): number => spinAt(orbit.angle(id), TURN_FIVE), place = ids.map((id) => ({ id, away: Math.abs(orbit.angle(id)) })).sort((x, y) => x.away - y.away);
      near(by(place[0].id), 0, 1e-9, `${front}: the one in front shows its icon`);
      near(by(place[3].id), Math.PI, 1e-9, `${front}: the one behind is plain`);
      near(by(place[1].id), by(place[2].id), 1e-9, `${front}: both neighbours are turned alike`);
      ok(by(place[1].id) > -0.25 && by(place[1].id) < Math.PI / 2, `${front}: ${by(place[1].id)}`);
    }
  });

  it('both directions show the same, and the turn goes a little too far and settles', () => {
    for (let angle = 0; angle < Math.PI; angle += 0.01) expect(spinAt(angle)).toBe(spinAt(-angle));
    const least = Math.min(...Array.from({ length: 1000 }, (_, i) => spinAt(i / 1000 * Math.PI)));
    ok(least < -0.05 && least > -0.25, `${least} rad past the front`);
  });

  it('dragged to both sides and thrown at full speed, no frame jumps', () => {
    const words = ['a', 'b', 'c', 'd'].map((id, index) => ({ id, ring: index % 2 }));
    for (const way of [1, -1]) {
      const orbit = createOrbit(words), before = new Map<string, { angle: number; spin: number }>();
      const look = (moved: string): void => words.forEach(({ id }) => {
        const angle = orbit.angle(id), spin = spinAt(angle), was = before.get(id);
        if (was) { const travel = Math.abs(Math.atan2(Math.sin(angle - was.angle), Math.cos(angle - was.angle))); ok(Math.abs(spin - was.spin) <= travel * 7 + 1e-9, `${id} jumps ${spin - was.spin} while ${moved}`); }
        before.set(id, { angle, spin });
      });
      orbit.grab(true);
      for (let i = 0; i < 400; i++) { orbit.drag(way * 0.03, way * 2); orbit.step(1 / 60); look('dragged'); }
      for (let i = 0; i < 400; i++) { orbit.drag(-way * 0.03, -way * 2); orbit.step(1 / 60); look('dragged back'); }
      orbit.grab(false);
      for (let i = 0; i < 20; i++) orbit.push(way * 1.6);
      for (let i = 0; i < 600; i++) { orbit.step(1 / 60); look('thrown'); }
    }
  });

  it('the pointer turns the icon to you from every place in half a second, and lets it go back', () => {
    for (const angle of [Math.PI, 2, 1.4, 0.2, -1.7]) {
      let hover = 0, was = spinOf(angle, hover);
      near(was, spinAt(angle), 1e-9, 'without the pointer');
      const play = (on: boolean, seconds: number): void => { for (let t = 0; t < seconds - 1e-9; t += 1 / 60) { hover = hoverStep(hover, on, 1 / 60); const now = spinOf(angle, hover); ok(Math.abs(now - was) < 0.33, `a jump of ${now - was}`); was = now; } };
      play(true, HOVER + 1 / 60); near(was, 0, 1e-9, 'called');
      play(false, HOVER / 2); play(true, HOVER / 3); play(false, HOVER); // the pointer changes its mind
      near(was, spinAt(angle), 1e-9, 'let go');
    }
    near(settle(0), 0, 1e-12, 'start'); near(settle(1), 1, 1e-12, 'end');
  });
});
