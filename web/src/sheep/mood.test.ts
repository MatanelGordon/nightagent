import { describe, expect, it } from 'vitest';
import { anger, calm, moodAt, moodLook, moodName, type Mood } from './mood';

describe('mood', () => {
  it('starts calm at level 0', () => {
    expect(calm.level).toBe(0);
  });

  it('goes one level up per click', () => {
    const one = anger(calm, 1000);
    expect(one).toEqual({ level: 1, since: 1000 });
    expect(anger(one, 1500).level).toBe(2);
  });

  it('never goes above 5', () => {
    let m: Mood = calm;
    for (let i = 0; i < 12; i++) m = anger(m, 1000 + i);
    expect(m.level).toBe(5);
  });

  it('loses one level every 8 s, in steps', () => {
    const m: Mood = { level: 3, since: 1000 };
    expect(moodAt(m, 1000).level).toBe(3);
    expect(moodAt(m, 8999).level).toBe(3);
    expect(moodAt(m, 9000).level).toBe(2);
    expect(moodAt(m, 16999).level).toBe(2);
    expect(moodAt(m, 17000).level).toBe(1);
    expect(moodAt(m, 25000).level).toBe(0);
  });

  it('never goes below 0', () => {
    expect(moodAt({ level: 2, since: 0 }, 1e9).level).toBe(0);
    expect(moodAt(calm, 1e9).level).toBe(0);
  });

  it('is pure: the same input gives the same output and the input is kept', () => {
    const m: Mood = Object.freeze({ level: 4, since: 500 });
    expect(moodAt(m, 20000)).toEqual(moodAt(m, 20000));
    expect(m).toEqual({ level: 4, since: 500 });
    const once = moodAt(m, 20000);
    expect(moodAt(once, 20000)).toEqual(once);
    expect(moodAt(once, 30000).level).toBe(moodAt(m, 30000).level);
  });

  it('changes nothing when time goes backwards', () => {
    const m: Mood = { level: 3, since: 5000 };
    expect(moodAt(m, 1000)).toEqual(m);
    expect(anger(m, 1000).level).toBe(4);
  });

  it('applies the decay first, then the click', () => {
    const m: Mood = { level: 3, since: 0 };
    expect(anger(m, 16000).level).toBe(2); // 3 - 2 + 1
    expect(anger(m, 100000)).toEqual({ level: 1, since: 100000 });
  });

  it('restarts the clock on a click', () => {
    const m = anger({ level: 2, since: 0 }, 7000);
    expect(m).toEqual({ level: 3, since: 7000 });
    expect(moodAt(m, 14999).level).toBe(3);
    expect(moodAt(m, 15000).level).toBe(2);
  });
});

describe('moodName and moodLook', () => {
  it('has six different short lower-case names', () => {
    const names = [0, 1, 2, 3, 4, 5].map(moodName);
    expect(new Set(names).size).toBe(6);
    for (const n of names) expect(n).toBe(n.toLowerCase());
    expect(names[0]).toBe('asleep on its feet');
    expect(names[5]).toBe('seeing red');
  });

  it('clamps a level outside 0 to 5', () => {
    expect(moodName(-3)).toBe(moodName(0));
    expect(moodName(9)).toBe(moodName(5));
    expect(moodLook(NaN)).toEqual(moodLook(0));
  });

  it('runs from moonlight to red, eyes from closed to wide', () => {
    const colours = [0, 1, 2, 3, 4, 5].map((l) => moodLook(l).wool);
    expect(new Set(colours).size).toBe(6);
    for (const c of colours) expect(c).toMatch(/^#[0-9a-f]{6}$/);
    const red = (c: string) => parseInt(c.slice(1, 3), 16) - parseInt(c.slice(3, 5), 16);
    for (let l = 1; l <= 5; l++) expect(red(colours[l])).toBeGreaterThan(red(colours[l - 1]));
    expect(moodLook(0).eye).toBe('closed');
    expect(moodLook(5).eye).toBe('wide');
  });

  it('raises brow (0 to 1) and speed (1 to about 2.2) with the level', () => {
    expect(moodLook(0).brow).toBe(0);
    expect(moodLook(5).brow).toBe(1);
    expect(moodLook(0).speed).toBe(1);
    expect(moodLook(5).speed).toBeCloseTo(2.2, 5);
    for (let l = 1; l <= 5; l++) {
      expect(moodLook(l).brow).toBeGreaterThan(moodLook(l - 1).brow);
      expect(moodLook(l).speed).toBeGreaterThan(moodLook(l - 1).speed);
    }
  });
});
