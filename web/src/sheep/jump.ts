// Where a sheep is on its endless loop over the fence: pure functions.
// The loop runs from the right (x = 1) over the fence (x = 0) to the left
// (x = -1). The sheep leaves the ground only near the fence.

import { moodLook } from './mood';

export const flock = 5;

const basePeriod = 8; // seconds for one crossing when calm
const reach = 0.3; // the jump spans x from reach to -reach
const crouch = 0.2; // width of the crouch before take-off and after landing

/** Seconds for one crossing at a mood level; the angrier, the shorter. */
export function period(level: number): number {
  return basePeriod / moodLook(level).speed;
}

export type Place = { x: number; y: number; squash: number };

/**
 * The place of sheep number `index` at `time` (seconds). x runs 1 to -1 and
 * wraps at the ends (the sheep is out of view there); y (0 ground, 1 top of
 * the arc) and squash (1 at rest, under 1 crouching at take-off and landing,
 * over 1 stretched in the air) are continuous, also at the wrap.
 */
export function sheepAt(time: number, index: number, level: number): Place {
  const turns = time / period(level) + index / flock;
  const phase = turns - Math.floor(turns);
  const x = 1 - 2 * phase;
  const u = x / reach; // 1 at take-off, -1 at landing
  if (Math.abs(u) < 1) {
    const y = 1 - u * u;
    return { x, y, squash: 1 + 0.15 * y };
  }
  // On the ground: crouch just before take-off (x > reach) and just after landing.
  const ahead = (x - reach) / crouch; // 0 at take-off, 1 away from it
  const behind = (-reach - x) / crouch; // 0 at landing, 1 away from it
  const bend = (t: number) => (t >= 0 && t < 1 ? Math.sin(Math.PI * (1 - t)) ** 2 : 0);
  const squash = 1 - 0.2 * bend(ahead) - 0.25 * bend(behind);
  return { x, y: 0, squash };
}
