// The frame budget. When frames are late it draws fewer pixels, and when that does not help it asks for the plain view.
const LEVELS = [2, 1.5, 1.25, 1, 0.75];
const WINDOW = 90;     // frames of one decision
const PATIENCE = 1500; // ms after which a slow machine gets its decision from fewer frames, but never from less than 12
const LATE = 21;       // ms: under 48 frames a second
const HOPELESS = 50;   // ms at the lowest level: under 20 frames a second

export type GovernorHooks = { onlevel(): void; onslow(reason: string): void };
export type Governor = {
  readonly ratio: number;
  readonly lite: boolean;
  rest(): void;
  measure(ms: number): void;
  stats(): { fps: number; p95: number; level: number };
};

export function createGovernor({ onlevel, onslow }: GovernorHooks): Governor {
  const start = LEVELS.findIndex((level) => level <= Math.max(1, Math.min(2, devicePixelRatio)));
  let level = Math.max(0, start), before = 0, steady = 0, times: number[] = [], spent = 0, skip = 30, average = 0, worst = 0, logged = performance.now();

  return {
    get ratio() { return LEVELS[level]; },
    // Late frames have brought it down to one pixel per point: the little moons then get fewer triangles too.
    get lite() { return level > Math.max(0, start) && LEVELS[level] <= 1; },
    // After a pause the first frames say nothing about the machine.
    rest() { times = []; spent = 0; skip = 30; },
    measure(ms) {
      if (skip > 0) { skip -= Math.max(1, ms / 17); return; } // about half a second
      times.push(ms); spent += ms;
      if (times.length < WINDOW && (spent < PATIENCE || times.length < 12)) return;
      const sorted = [...times].sort((a, b) => a - b), count = sorted.length, middle = sorted[Math.floor(count / 2)];
      average = spent / count;
      worst = sorted[Math.floor(count * 0.95)];
      times = []; spent = 0;
      if (performance.now() - logged > 10_000) { logged = performance.now(); console.info(`[moon] ${(1000 / average).toFixed(0)} fps, 95 % of the frames under ${worst.toFixed(1)} ms, ${LEVELS[level]} pixels per point`); }
      // The median, because one long frame is not a slow machine.
      if (middle <= LATE) { before = 0; return; }
      if (middle > HOPELESS && (steady || level === LEVELS.length - 1)) return onslow('This device draws the 3D moon too slowly.');
      // A display or a battery saver that allows 30 frames a second is not helped by fewer pixels: take the last step back.
      if (before && middle > before * 0.9) { steady = middle; before = 0; level--; skip = 30; onlevel(); return; }
      if (steady && middle < steady * 1.4) return;
      steady = 0;
      if (level < LEVELS.length - 1) { before = middle; level++; skip = 30; onlevel(); }
    },
    stats: () => ({ fps: average ? 1000 / average : 0, p95: worst, level: LEVELS[level] })
  };
}
