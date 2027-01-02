import { beforeAll, describe, expect, it, vi } from 'vitest';
import { createGovernor } from './governor';

beforeAll(() => { vi.stubGlobal('devicePixelRatio', 2); });

// Runs frames whose length depends on the level, and answers what the governor did.
function play(length: (ratio: number) => number, frames = 3000): { ratio: number; told: string[] } {
  const told: string[] = [];
  const governor = createGovernor({ onlevel() {}, onslow: (why) => told.push(why) });
  for (let i = 0; i < frames && !told.length; i++) governor.measure(length(governor.ratio));
  return { ratio: governor.ratio, told };
}

describe('governor', () => {
  it('a fast machine keeps every pixel', () => expect(play(() => 16.7)).toEqual({ ratio: 2, told: [] }));
  it('a display that allows 30 frames a second keeps them too, as fewer pixels would not help', () => expect(play(() => 33.3)).toEqual({ ratio: 2, told: [] }));
  it('a weak graphics card gets fewer pixels until it is fast enough', () => expect(play((ratio) => 10 * ratio * ratio).ratio).toBe(1.25));
  it('a machine that stays hopeless gets the plain view', () => expect(play(() => 80).told).toHaveLength(1));
  it('only a machine that was slowed down to one pixel per point draws simpler moons', () => {
    const play2 = (length: (ratio: number) => number) => { const governor = createGovernor({ onlevel() {}, onslow() {} }); for (let i = 0; i < 3000; i++) governor.measure(length(governor.ratio)); return governor; };
    expect(play2(() => 16.7).lite).toBe(false);
    const slow = play2((ratio) => 24 * ratio ** 1.5); // fewer pixels help, but only the lowest steps are fast enough
    expect(slow.ratio <= 1 && slow.lite, `${slow.ratio}`).toBe(true);
  });
  it('a very slow machine gets its first step within three seconds, and one long frame is not a slow machine', () => {
    const governor = createGovernor({ onlevel() {}, onslow() {} });
    let passed = 0;
    while (governor.ratio === 2 && passed < 10_000) { governor.measure(120); passed += 120; }
    expect(passed, `${passed} ms`).toBeLessThanOrEqual(3000);
    const fine = createGovernor({ onlevel() {}, onslow() {} });
    for (let i = 0; i < 2000; i++) fine.measure(i % 100 ? 16.7 : 900);
    expect(fine.ratio).toBe(2);
  });
});
