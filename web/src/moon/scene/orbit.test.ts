import { describe, expect, it } from 'vitest';
import { createOrbit, layoutFor, limbOf, pointOn, stillAngle, TAU, wordAt, wrap, type Orbit, type Word } from './orbit';

const ok = (value: boolean, message?: string): void => { if (!value) expect.fail(message ?? 'not true'); };
const words: Word[] = ['a', 'b', 'c', 'd'].map((id) => ({ id, ring: 0 })).concat(['e', 'f', 'g', 'h'].map((id) => ({ id, ring: 1 })));
const run = (orbit: Orbit, seconds: number): void => { for (let t = 0; t < seconds; t += 1 / 60) orbit.step(1 / 60); };

describe('orbit', () => {
  it('a push speeds the words up and friction brings them back to the slow drift', () => {
    const orbit = createOrbit(words);
    orbit.push(4);
    ok(orbit.state.speed > 3.9);
    run(orbit, 12);
    ok(Math.abs(orbit.state.speed - 0.07) < 0.01, `${orbit.state.speed}`);
  });

  it('the drift goes on in the direction of the last push', () => {
    const orbit = createOrbit(words);
    orbit.push(-3);
    run(orbit, 12);
    ok(orbit.state.speed < 0);
  });

  it('the outer ring lags a push and then falls back into step, so calm words do not meet', () => {
    const orbit = createOrbit(words);
    run(orbit, 3);
    orbit.push(5);
    run(orbit, 0.25);
    ok(Math.abs(orbit.state.phase - orbit.state.outer) > 0.1);
    run(orbit, 10);
    ok(Math.abs(orbit.state.phase - orbit.state.outer) < 0.03, `${orbit.state.phase - orbit.state.outer}`);
    const angles = words.map((word) => orbit.angle(word.id)).sort((x, y) => x - y);
    angles.forEach((angle, index) => ok(Math.abs(wrap(angles[(index + 1) % 8] - angle)) > 0.45));
  });

  it('a word that gets the focus comes to the front and stays there', () => {
    const orbit = createOrbit(words);
    for (const id of ['c', 'f', 'h', 'a']) {
      orbit.bringToFront(id);
      run(orbit, 2.5);
      expect(orbit.front()).toBe(id);
      ok(Math.abs(orbit.angle(id)) < 0.03, `${id} ${orbit.angle(id)}`);
    }
  });

  it('a held orbit stops, and a late frame does not throw the springs off', () => {
    const orbit = createOrbit(words);
    orbit.push(5);
    orbit.hold(true);
    run(orbit, 1);
    ok(Math.abs(orbit.state.speed) < 0.01);
    orbit.hold(false);
    orbit.step(30);
    ok(Number.isFinite(orbit.state.outer) && Math.abs(orbit.state.phase - orbit.state.outer) < 1);
  });

  it('a dragged orbit follows the hand one to one and is thrown when it is let go', () => {
    const orbit = createOrbit(words), before = orbit.state.phase;
    orbit.grab(true);
    for (let i = 0; i < 30; i++) { orbit.drag(0.02, 1.2); orbit.step(1 / 60); }
    ok(Math.abs(orbit.state.phase - before - 0.6) < 1e-9);
    orbit.grab(false);
    run(orbit, 0.5);
    ok(orbit.state.phase - before > 0.9);
  });

  it('four words alone share one ring evenly', () => {
    const orbit = createOrbit(words.slice(0, 4));
    expect(new Set(words.slice(0, 4).map((word) => orbit.angle(word.id).toFixed(3))).size).toBe(4);
  });
});

describe('layout of eight', () => {
  it('calm moons and their names never touch each other, on a desktop, a tablet and a phone', () => {
    const names = ['Prompts', 'Schedules', 'Runs', 'Activity', 'Queue', 'Projects', 'Reports', 'History'];
    const list = names.map((id, index) => ({ id, ring: index < 4 ? 0 : 1 }));
    for (const [width, height] of [[2560, 1440], [1920, 1080], [1440, 900], [1024, 700], [820, 1180], [390, 844], [360, 640], [844, 390]]) {
      const layout = layoutFor(width, height), orbit = createOrbit(list), font = width < 380 || height < 520 ? 14 : width < 800 ? 15 : Math.max(16, Math.min(height * 0.0205, width * 0.025, 26)); // As in home.css.
      for (let t = 0; t < 95; t += 0.1) {
        orbit.step(0.1);
        const all = list.map(({ id, ring }) => {
          const size = { w: id.length * font * 0.56, h: font * 1.25 + 5 };
          const at = wordAt({ ring: layout.rings[ring], angle: orbit.angle(id), swell: 0, radius: layout.radius, moon: layout.moon, size, width, tall: layout.tall }), r = layout.moon * at.scale / 2;
          ok(r * 2 >= 40, `${width}x${height}: ${id} is ${r * 2} px`);
          ok(Math.abs(at.x) + Math.max(r, size.w * at.scale / 2) <= width / 2, `${width}x${height}: ${id} leaves the window`);
          return { id, x: at.x, y: at.y, r, w: size.w * at.scale / 2, top: at.y + r + 5 * at.scale, end: at.y + r + size.h * at.scale };
        });
        for (const a of all) for (const b of all) {
          if (a === b) continue;
          const where = `${width}x${height}: ${a.id} and ${b.id} at ${t.toFixed(1)} s`;
          ok(Math.hypot(a.x - b.x, a.y - b.y) >= a.r + b.r, `moons, ${where}`);
          ok(Math.abs(a.x - b.x) >= a.w + b.w || a.end <= b.top || b.end <= a.top, `names, ${where}`);
          ok(Math.hypot(Math.max(0, Math.abs(a.x - b.x) - a.w), Math.max(0, a.top - b.y, b.y - a.end)) >= b.r, `name and moon, ${where}`);
        }
      }
    }
  });

  it('the still layout keeps every moon outside the big one, inside the window and off its neighbours', () => {
    for (const [width, height] of [[1440, 900], [390, 844], [820, 1180], [1024, 600], [844, 390]]) {
      const layout = layoutFor(width, height, true), at = Array.from({ length: 8 }, (_, i) => pointOn(layout.rings[0], (i + 0.5) * Math.PI / 4)).map(({ x, y }) => [x * layout.radius, y * layout.radius]), name = height < 520 ? 20 : 30;
      at.forEach(([x, y], i) => {
        ok(Math.hypot(x, y) > limbOf(layout.radius) + layout.moon / 2, `${width}: ${i} touches the big moon`);
        ok(Math.abs(x) + layout.moon / 2 < width / 2);
        ok(Math.abs(y) + layout.moon / 2 + name < height / 2 - (height < 520 ? 0 : 40), `${width}: ${i} at ${y}`);
        const [x2, y2] = at[(i + 1) % 8];
        ok(Math.hypot(x - x2, y - y2) > layout.moon + (Math.abs(x - x2) < layout.moon * 0.7 ? name : 0), `${width}: ${i} touches the next one`);
      });
    }
  });
});

// The least room in pixels between two moons, two names, a name and another moon, and to the side of the window, over a whole turn.
const windows = [[2560, 1440], [1920, 1080], [1440, 900], [1024, 700], [820, 1180], [390, 844], [360, 640], [844, 390]];
const eight = ['Prompts', 'Queue', 'Schedules', 'Projects', 'Runs', 'Reports', 'Activity', 'History'].map((id, index) => ({ id, ring: index % 2 }));
const five = ['Runs', 'History', 'Schedules', 'Logs', 'Projects'].map((id, index) => ({ id, ring: index % 2 }));
const four = five.slice(0, 4);
function apart(list: Word[], width: number, height: number) {
  const layout = layoutFor(width, height, false, list.length), orbit = createOrbit(list), font = width < 380 || height < 520 ? 14 : width < 800 ? 15 : Math.max(16, Math.min(height * 0.0205, width * 0.025, 26));
  const least = { moons: Infinity, names: Infinity, named: Infinity, inside: Infinity };
  const see = (what: keyof typeof least, value: number): void => { least[what] = Math.min(least[what], value); };
  for (let t = 0; t < 95; t += 0.1) {
    orbit.step(0.1);
    const all = list.map(({ id, ring }) => {
      const size = { w: id.length * font * 0.56, h: font * 1.25 + 5 }, at = wordAt({ ring: layout.rings[ring], angle: orbit.angle(id), swell: 0, radius: layout.radius, moon: layout.moon, size, width, tall: layout.tall }), r = layout.moon * at.scale / 2;
      return { x: at.x, y: at.y, r, w: size.w * at.scale / 2, top: at.y + r + 5 * at.scale, end: at.y + r + size.h * at.scale };
    });
    for (const a of all) {
      see('inside', width / 2 - Math.abs(a.x) - Math.max(a.r, a.w));
      for (const b of all) if (a !== b) {
        see('moons', Math.hypot(a.x - b.x, a.y - b.y) - a.r - b.r);
        see('names', Math.max(Math.abs(a.x - b.x) - a.w - b.w, b.top - a.end, a.top - b.end));
        see('named', Math.hypot(Math.max(0, Math.abs(a.x - b.x) - a.w), Math.max(0, a.top - b.y, b.y - a.end)) - b.r);
      }
    }
  }
  return least;
}

// The gaps between the moons around the ring, each as the angle of the place it would have without the lingering.
const gaps = (orbit: Orbit, list: Word[]): number[] => {
  const at = list.map(({ id }) => orbit.angle(id)).map((angle) => { let mean = angle; for (let i = 0; i < 40; i++) mean = angle + 0.3 * Math.sin(mean); return mean; }).sort((x, y) => x - y);
  return at.map((angle, i) => Math.abs(wrap(at[(i + 1) % list.length] - angle)));
};

describe('five moons', () => {
  it('stand evenly, whatever their ring, and stay so after a push', () => {
    const orbit = createOrbit(five);
    gaps(orbit, five).forEach((gap) => ok(Math.abs(gap - Math.PI * 2 / 5) < 1e-6, `${gap}`));
    orbit.push(5); run(orbit, 14);
    gaps(orbit, five).forEach((gap) => ok(Math.abs(gap - Math.PI * 2 / 5) < 0.03, `${gap}`));
    for (const { id } of five) { orbit.bringToFront(id); run(orbit, 2.5); expect(orbit.front()).toBe(id); }
  });

  it('and their names have more room than eight, and are larger', () => {
    for (const [width, height] of windows) {
      const room = apart(five, width, height), before = apart(eight, width, height);
      ok(layoutFor(width, height, false, 5).moon > layoutFor(width, height).moon * 1.1 || width < 380 || height < 400, `${width}x${height}`);
      ok(room.moons > 8 && room.names > 8 && room.named > 3, `${width}x${height}: ${JSON.stringify(room)}`);
      ok(room.inside >= 0, `${width}x${height}: a moon leaves the window`);
      ok(room.names > before.names, `${width}x${height}: names ${room.names}, were ${before.names}`);
    }
  });

  it('the still layout begins at the top and keeps clear of the big moon, names included', () => {
    for (const [width, height] of [[1440, 900], [390, 844], [820, 1180], [1024, 600], [844, 390]]) {
      const layout = layoutFor(width, height, true, 5), name = height < 520 ? 20 : 30, half = layout.moon / 2;
      const at = five.map((_, i) => pointOn(layout.rings[0], stillAngle(i, 5))).map(({ x, y }) => [x * layout.radius, -y * layout.radius]);
      ok(Math.abs(at[0][0]) < 1e-6 && at[0][1] < 0 && at[1][0] > 0, 'the first on top, the second to its right');
      at.forEach(([x, y], i) => {
        ok(Math.hypot(x, y) > limbOf(layout.radius) + half, `${width}: ${i} touches the big moon`);
        if (Math.abs(x) < 40 && height >= 520) ok(-y - half - name > limbOf(layout.radius) - 6, `${width}: the name of ${i} lies on the big moon`);
        ok(Math.abs(x) + half < width / 2 && Math.abs(y) + half < height * (0.5 + (y < 0 ? 1 : -1) * layout.centre), `${width}: ${i} leaves the window`);
        const [x2, y2] = at[(i + 1) % 5];
        ok(Math.hypot(x - x2, y - y2) > layout.moon + name, `${width}: ${i} touches the next one`);
      });
    }
  });

  it('keep the order of the list around the ring, and the same drift as before', () => {
    const orbit = createOrbit(five), order = () => five.map(({ id }) => ({ id, at: wrap(orbit.angle(id)) })).sort((x, y) => x.at - y.at).map(({ id }) => id);
    const ids = five.map(({ id }) => id), cyclic = (seen: string[]) => { const from = seen.indexOf(ids[0]); return [...seen.slice(from), ...seen.slice(0, from)]; };
    expect(cyclic(order())).toEqual(ids);
    orbit.push(5); run(orbit, 14);
    expect(cyclic(order())).toEqual(ids);
    ok(Math.abs(orbit.state.speed - 0.085) < 0.01, `${orbit.state.speed}`);
  });
});

describe('four moons', () => {
  it('two on the inner ring and two on the outer stand 90 degrees apart, and stay so after a push', () => {
    const orbit = createOrbit(four);
    expect(four.filter(({ ring }) => ring === 0)).toHaveLength(2);
    gaps(orbit, four).forEach((gap) => ok(Math.abs(gap - Math.PI / 2) < 1e-6, `${gap}`));
    orbit.push(5); run(orbit, 14);
    gaps(orbit, four).forEach((gap) => ok(Math.abs(gap - Math.PI / 2) < 0.03, `${gap}`));
    ok(Math.abs(orbit.state.speed - 0.085) < 0.01, `${orbit.state.speed}`);
  });

  it('keep the order of the list around the ring, and each one can be brought to the front', () => {
    const orbit = createOrbit(four), ids = four.map(({ id }) => id);
    const order = () => four.map(({ id }) => ({ id, at: wrap(orbit.angle(id)) })).sort((x, y) => x.at - y.at).map(({ id }) => id);
    const cyclic = (seen: string[]) => { const from = seen.indexOf(ids[0]); return [...seen.slice(from), ...seen.slice(0, from)]; };
    expect(cyclic(order())).toEqual(ids);
    for (const { id } of four) {
      orbit.bringToFront(id); run(orbit, 2.5);
      expect(orbit.front()).toBe(id);
      ok(Math.abs(orbit.angle(id)) < 0.03, `${id} ${orbit.angle(id)}`);
      expect(cyclic(order())).toEqual(ids);
    }
  });

  it('start like five: the first one ends in front after the first turn, and the rest follow at a quarter each', () => {
    const orbit = createOrbit(four);
    orbit.pose('Runs', 0);
    expect(orbit.front()).toBe('Runs');
    const angles = four.map(({ id }) => Math.abs(wrap(orbit.angle(id)))).sort((x, y) => x - y);
    ok(Math.abs(angles[0]) < 1e-9, `${angles}`);
    ok(angles[1] > 1 && angles[1] < 1.6 && Math.abs(angles[1] - angles[2]) < 1e-6 && angles[3] > 2.6, `${angles}`);
  });

  it('and their names have room: apart from each other, inside the window, whatever the window', () => {
    for (const [width, height] of windows) {
      const room = apart(four, width, height), more = apart(five, width, height);
      ok(room.moons > 8 && room.names > 8 && room.named > 3, `${width}x${height}: ${JSON.stringify(room)}`);
      ok(room.inside >= 0, `${width}x${height}: a moon leaves the window`);
      ok(room.moons >= more.moons - 1e-9 || room.names >= more.names - 1e-9, `${width}x${height}: four have no more room than five`);
      expect(layoutFor(width, height, false, 4)).toEqual(layoutFor(width, height, false, 5));
    }
  });

  it('the still layout begins at the top, goes round with the clock and keeps clear of the big moon', () => {
    for (const [width, height] of [[1440, 900], [390, 844], [820, 1180], [1024, 600], [844, 390]]) {
      const layout = layoutFor(width, height, true, 4), name = height < 520 ? 20 : 30, half = layout.moon / 2;
      const at = four.map((_, i) => pointOn(layout.rings[0], stillAngle(i, 4))).map(({ x, y }) => [x * layout.radius, -y * layout.radius]);
      ok(Math.abs(at[0][0]) < 1e-6 && at[0][1] < 0 && at[1][0] > 0, 'the first on top, the second to its right');
      expect(stillAngle(1, 4) - stillAngle(0, 4)).toBeCloseTo(-TAU / 4, 12);
      at.forEach(([x, y], i) => {
        ok(Math.hypot(x, y) > limbOf(layout.radius) + half, `${width}: ${i} touches the big moon`);
        ok(Math.abs(x) + half < width / 2 && Math.abs(y) + half < height * (0.5 + (y < 0 ? 1 : -1) * layout.centre), `${width}: ${i} leaves the window`);
        const [x2, y2] = at[(i + 1) % 4];
        ok(Math.hypot(x - x2, y - y2) > layout.moon + name, `${width}: ${i} touches the next one`);
      });
    }
  });
});
