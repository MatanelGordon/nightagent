import { describe, expect, it } from 'vitest';
import { flock, period, sheepAt } from './jump';

const levels = [0, 1, 2, 3, 4, 5];

describe('sheepAt', () => {
  it('keeps five sheep', () => {
    expect(flock).toBe(5);
  });

  it('starts at the right, crosses the fence at the top, ends at the left', () => {
    const p = period(0);
    expect(sheepAt(0, 0, 0).x).toBeCloseTo(1, 9);
    const top = sheepAt(p / 2, 0, 0);
    expect(top.x).toBeCloseTo(0, 9);
    expect(top.y).toBeCloseTo(1, 9);
    expect(sheepAt(p - 1e-9, 0, 0).x).toBeCloseTo(-1, 6);
  });

  it('is periodic in time', () => {
    for (const level of levels) {
      for (const t of [0, 0.7, 3.3, 5.1]) {
        const a = sheepAt(t, 2, level);
        const b = sheepAt(t + 4 * period(level), 2, level);
        expect(b.x).toBeCloseTo(a.x, 6);
        expect(b.y).toBeCloseTo(a.y, 6);
        expect(b.squash).toBeCloseTo(a.squash, 6);
      }
    }
  });

  it('has no seam: y and squash are continuous and x is 1 or -1 at the wrap', () => {
    for (const level of levels) {
      const p = period(level);
      for (let k = 1; k <= 20; k++) {
        const before = sheepAt(k * p - 1e-6, 0, level);
        const after = sheepAt(k * p + 1e-6, 0, level);
        expect(before.x).toBeCloseTo(-1, 3);
        expect(after.x).toBeCloseTo(1, 3);
        expect(after.y).toBeCloseTo(before.y, 6);
        expect(after.squash).toBeCloseTo(before.squash, 6);
      }
    }
  });

  it('moves without a jump in x, y or squash away from the wrap', () => {
    const step = 0.002;
    for (const level of [0, 5]) {
      let prev = sheepAt(0.001, 1, level);
      for (let t = 0.001 + step; t < 3 * period(level); t += step) {
        const cur = sheepAt(t, 1, level);
        if (Math.abs(cur.x - prev.x) < 1) {
          expect(Math.abs(cur.y - prev.y)).toBeLessThan(0.02);
          expect(Math.abs(cur.squash - prev.squash)).toBeLessThan(0.02);
        }
        prev = cur;
      }
    }
  });

  it('spaces the sheep evenly by index', () => {
    const xs = Array.from({ length: flock }, (_, i) => sheepAt(1.3, i, 0).x);
    const gaps = xs.map((x, i) => (((x - xs[(i + 1) % flock]) / 2) % 1 + 1) % 1);
    for (const g of gaps) expect(g).toBeCloseTo(1 / flock, 6);
    expect(new Set(xs.map((x) => x.toFixed(6))).size).toBe(flock);
  });

  it('is in the air only near the fence', () => {
    for (const level of levels) {
      let air = 0;
      let total = 0;
      for (let t = 0; t < period(level); t += period(level) / 1000) {
        const p = sheepAt(t, 0, level);
        total++;
        if (p.y > 0) {
          air++;
          expect(Math.abs(p.x)).toBeLessThan(0.35);
        } else {
          expect(p.y).toBe(0);
        }
        expect(p.y).toBeGreaterThanOrEqual(0);
        expect(p.y).toBeLessThanOrEqual(1);
      }
      expect(air / total).toBeLessThan(0.4);
      expect(air).toBeGreaterThan(0);
    }
  });

  it('is faster with the level', () => {
    for (let l = 1; l <= 5; l++) expect(period(l)).toBeLessThan(period(l - 1));
    expect(period(0) / period(5)).toBeCloseTo(2.2, 5);
    // At 3 s the angry sheep has gone further on its way.
    expect(sheepAt(3, 0, 5).x).toBeLessThan(sheepAt(3, 0, 0).x);
  });

  it('squashes on take-off and landing and stretches in the air, within bounds', () => {
    let crouched = false;
    let stretched = false;
    for (const level of levels) {
      for (let t = 0; t < period(level); t += period(level) / 2000) {
        const p = sheepAt(t, 0, level);
        expect(p.squash).toBeGreaterThanOrEqual(0.7);
        expect(p.squash).toBeLessThanOrEqual(1.2);
        if (p.y > 0) {
          expect(p.squash).toBeGreaterThanOrEqual(1);
          if (p.squash > 1.1) stretched = true;
        } else if (p.squash < 1) {
          crouched = true;
        }
      }
    }
    expect(crouched).toBe(true);
    expect(stretched).toBe(true);
    expect(sheepAt(0, 0, 0).squash).toBe(1); // at rest, far from the fence
  });

  it('works for negative time too', () => {
    const p = sheepAt(-1.5, 3, 2);
    expect(p.x).toBeGreaterThanOrEqual(-1);
    expect(p.x).toBeLessThanOrEqual(1);
    expect(p.x).toBeCloseTo(sheepAt(-1.5 + period(2), 3, 2).x, 6);
  });
});
