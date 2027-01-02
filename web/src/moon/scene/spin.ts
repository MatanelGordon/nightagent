// Which side a little moon shows. Plain numbers, so spin.test.ts can check that it never jumps.
import type { Turn } from '../contracts';
import { wrap } from './orbit';

// Angles on the ring, 0 in front and ±π behind the big moon. Farther back than `from` the plain side looks at you;
// nearer than `to` the icon does. between them the moon turns by half a turn.
export const TURN: Turn = { from: 2.2, to: 0.9, over: 0.05 };
// Up to five moons are farther apart. With one in front its two neighbours show their icons in full, and the two behind are plain.
export const TURN_FIVE: Turn = { from: 2.3, to: 1.05, over: 0.05 };
export const HOVER = 0.5; // s: a moon under the pointer turns its icon to you

const clamp = (value: number): number => Math.max(0, Math.min(1, value));
// 0 to 1, a little past it, and back to rest: a heavy thing that settles.
export function settle(t: number, over = TURN.over): number {
  const u = clamp(t / 0.8), rest = clamp((t - 0.64) / 0.36);
  return u * u * u * (u * (u * 6 - 15) + 10) + over * Math.sin(Math.PI * rest) ** 2;
}

// The turn for a place on the ring: π shows the plain side, 0 the icon. It depends on the place alone, so it is the same in
// both directions and at every speed, and it is flat at ±π, where the angle starts again.
export const spinAt = (angle: number, { from, to, over }: Turn = TURN): number => Math.PI * (1 - settle(clamp((from - Math.abs(wrap(angle))) / (from - to)), over));

// hover: 0 to 1, how far the pointer has called the moon. At 1 the icon is in front wherever the moon is.
export const spinOf = (angle: number, hover = 0, turn: Turn = TURN): number => spinAt(angle, turn) * (1 - settle(hover, turn.over));

// The next hover value. It runs in a straight line and settle() gives it its weight, so it can turn around at any moment.
export const hoverStep = (hover: number, on: boolean, dt: number, seconds = HOVER): number => clamp(hover + (on ? dt : -dt) / seconds);
