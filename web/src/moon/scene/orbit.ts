// The orbits as plain numbers: no three.js and no DOM, so orbit.test.ts can check the feel.
//
// Two rings share one clock. A push turns the inner ring; the outer one is heavier and is pulled after it until both
// are in resonance again, half a gap apart. That is why two words never stand on each other when the rings are calm.

export const EYE = 7;      // distance of the camera, in radii of the moon
export const TAU = Math.PI * 2;
export const wrap = (angle: number): number => angle - TAU * Math.round(angle / TAU);

const DRIFT = 0.07;       // rad/s when nobody touches it: one turn in 90 s. More words (more than five) drift a little slower, and
const PACE = 0.085;       // up to five the next one does not take too long to come to the front: one turn in 74 s
const FRICTION = 0.75;    // 1/s: a push loses half of its speed in about 0.9 s
const MAX_SPEED = 5.5;    // rad/s
const LINGER = 0.3;       // eccentricity: a word is slow in front (far from the planet) and fast behind the moon
const PULL = 16;          // 1/s²: the resonance between the rings
const SEEK = 46;          // 1/s²: a word that has the focus is brought to the front

export type Word = { id: string; ring: number };
export type Slot = { ring: number; offset: number };
export type OrbitState = {
  phase: number; speed: number; outer: number; outerSpeed: number; way: number; swell: number;
  held: boolean; grabbed: boolean; target: number | null;
};
export type Orbit = {
  state: OrbitState;
  setWords(list: Word[]): void;
  step(seconds: number): void;
  push(amount: number): void;
  drag(angle: number, speed: number): void;
  grab(on: boolean): void;
  hold(on: boolean): void;
  bringToFront(id: string | null): void;
  pose(id: string, angle: number): void;
  angle(id: string): number;
  front(): string | null;
};

// Up to five words (four or five moons) start farther back and drift at PACE. The base app has four or five.
export function createOrbit(words: Word[]): Orbit {
  // The home opens with a push. Up to five start farther back, so that the first one ends in front.
  const few = words.length <= 5;
  const start = few ? -3.35 : -0.35;
  const state: OrbitState = { phase: start, speed: 0, outer: start, outerSpeed: 0, way: 1, swell: 0, held: false, grabbed: false, target: null };
  const drift = few ? PACE : DRIFT;
  let slots = place(words);

  function place(list: Word[]): Map<string, Slot> {
    const result = new Map<string, Slot>(), rings = [0, 1].map((ring) => list.filter((word) => word.ring === ring).length);
    // Rings of different sizes cannot both be even and keep out of each other's way. Together the words still are.
    if (rings[0] !== rings[1] && rings[0] && rings[1]) return new Map(list.map((word, index) => [word.id, { ring: word.ring, offset: index * TAU / list.length }]));
    for (const ring of [0, 1]) {
      const own = list.filter((word) => word.ring === ring);
      const both = list.some((word) => word.ring !== ring);
      own.forEach((word, index) => result.set(word.id, { ring, offset: (index + (ring && both ? 0.5 : 0)) * TAU / own.length }));
    }
    return result;
  }

  const slotOf = (id: string): Slot => {
    const slot = slots.get(id);
    if (!slot) throw new Error(`orbit: no word ${id}`);
    return slot;
  };
  const mean = (id: string): number => {
    const slot = slotOf(id);
    return slot.offset + (slot.ring ? state.outer : state.phase);
  };

  function advance(dt: number): void {
    if (state.grabbed) {
      // drag() has moved the phase already; the speed is only kept for the throw.
    } else if (state.target !== null) {
      state.speed += (SEEK * wrap(state.target - state.phase) - 2 * Math.sqrt(SEEK) * state.speed) * dt;
    } else if (state.held) {
      state.speed *= Math.exp(-9 * dt);
    } else {
      const rest = drift * state.way;
      state.speed = rest + (state.speed - rest) * Math.exp(-FRICTION * dt);
    }
    if (!state.grabbed) state.phase += state.speed * dt;
    state.outerSpeed += (PULL * (state.phase - state.outer) - 2 * 0.62 * Math.sqrt(PULL) * (state.outerSpeed - state.speed)) * dt;
    state.outer += state.outerSpeed * dt;
    // Speed lifts the words to a wider orbit, and they fall back as it fades.
    const wide = Math.min(1, Math.abs(state.speed) / 4);
    state.swell += (wide - state.swell) * (1 - Math.exp(-3.5 * dt));
  }

  return {
    state,
    setWords(list) { slots = place(list); state.target = null; },
    // Small steps keep the springs stable when a frame is late. A long gap (a hidden tab) is not caught up.
    step(seconds) {
      for (let left = Math.min(seconds, 0.1); left > 0; left -= 1 / 120) advance(Math.min(left, 1 / 120));
    },
    push(amount) {
      state.target = null;
      state.speed = Math.max(-MAX_SPEED, Math.min(MAX_SPEED, state.speed + amount));
      if (amount) state.way = Math.sign(state.speed) || state.way;
    },
    // While a finger or a pressed mouse holds the rings they follow it one to one.
    drag(angle, speed) {
      state.target = null;
      state.phase += angle;
      state.speed = Math.max(-MAX_SPEED, Math.min(MAX_SPEED, speed));
      if (speed) state.way = Math.sign(speed);
    },
    grab(on) { state.grabbed = on; },
    hold(on) { state.held = on; },
    // Aims for where the word is once both rings are in step, not for where the lag of the outer ring has it now.
    bringToFront(id) { state.target = id && slots.has(id) ? state.phase - wrap(slotOf(id).offset + state.phase) : null; },
    // 0 is in front, ±π is behind the moon.
    // Puts a word at an angle and keeps it there, for the pictures of the tools.
    pose(id, angle) {
      let at = angle;
      for (let i = 0; i < 30; i++) at = angle + LINGER * Math.sin(at);
      state.phase = state.outer = at - slotOf(id).offset; state.speed = state.outerSpeed = 0; state.held = true; state.target = state.phase;
    },
    angle(id) { const at = wrap(mean(id)); return at - LINGER * Math.sin(at); },
    front() {
      let best: string | null = null, distance = Infinity;
      for (const id of slots.keys()) { const away = Math.abs(wrap(mean(id))); if (away < distance) { best = id; distance = away; } }
      return best;
    }
  };
}

export type Ring = { rx: number; rz: number; tilt: number; roll: number };
export type Point = { x: number; y: number; z: number };

// A point of a ring in the space of the moon (radius 1): x to the right, y up, z to the eye.
export function pointOn(ring: Ring, angle: number, swell = 0): Point {
  const grow = 1 + swell * 0.13;
  const x = ring.rx * grow * Math.sin(angle), depth = ring.rz * grow * Math.cos(angle);
  const y = -depth * Math.sin(ring.tilt), z = depth * Math.cos(ring.tilt);
  return { x: x * Math.cos(ring.roll) - y * Math.sin(ring.roll), y: x * Math.sin(ring.roll) + y * Math.cos(ring.roll), z };
}

// The edge of the moon as the camera sees it, in pixels.
export const limbOf = (radius: number): number => radius * EYE / Math.sqrt(EYE * EYE - 1);
const mix = (a: number, b: number, t: number): number => a + (b - a) * t;

export type WordInput = {
  ring: Ring; angle: number; swell: number; radius: number; moon: number; size: { w: number; h: number };
  width: number; tall: boolean; still?: boolean; clear?: number; grow?: number;
};
export type WordPlace = { x: number; y: number; z: number; near: number; scale: number; close: number };

// Where a little moon stands on the screen, in pixels from the middle of the big one. moon: its diameter at scale 1;
// size: its name below it, with the gap in its height. close: 1 in front, 0 behind.
export function wordAt({ ring, angle, swell, radius, moon, size, width, tall, still, clear = 0, grow = 0 }: WordInput): WordPlace {
  const point = pointOn(ring, angle, swell), near = EYE / (EYE - point.z), away = near * radius * (1 + clear * 0.35);
  const close = still ? 0.55 : 0.5 + 0.5 * Math.cos(angle);
  const [back, front] = tall || moon < 60 ? [0.84, 1.08] : [0.72, 1.2]; // small moons keep more of their size
  const calm = still ? 1 : mix(back, front, close * close), scale = mix(calm, Math.max(calm * 1.1, still ? 1.1 : mix(back, front, 0.45)), grow) * (1 + clear * 0.25);
  const half = { w: Math.max(size.w, moon) * scale / 2, h: moon * scale / 2 }, side = Math.max(0, width / 2 - half.w - 4);
  const x = Math.max(-side, Math.min(side, point.x * away));
  let y = -point.y * away;
  // Behind the big moon a little one slides along its edge, as a moonrise, and is never hidden. Its name goes with it.
  const edge = limbOf(radius) + half.h + size.h * scale + 2, over = Math.max(0, Math.abs(x) - half.w * 0.5);
  if (!still && point.z < 0 && over < edge) y = Math.min(y, -Math.sqrt(edge * edge - over * over));
  return { x, y, z: point.z, near, scale, close };
}

const flat = (rx: number, rz: number): Ring[] => [0, 1].map(() => ({ rx, rz, tilt: Math.PI / 2, roll: 0 }));

// The angle of a moon in the still view. Up to five begin at the top and go round with the clock (four stand 90° apart, five 72°);
// more are as in version 3.
export const stillAngle = (index: number, count: number): number => (count <= 5 ? Math.PI - index * TAU / count : Math.PI + (index + 0.5) * TAU / count);

export type Layout = { tall: boolean; radius: number; moon: number; centre: number; rings: Ring[] };

// The size of the moon in pixels, of a little moon, and the two rings for a window. With still, all stand around the moon.
// The shapes were searched by a script so that calm moons and their names never touch (orbit.test.ts). Up to five have more
// room than more: larger moons, and wider apart. Four use the shapes of five, as they have even more room.
export function layoutFor(width: number, height: number, still = false, count = 8): Layout {
  const tall = width < height * 0.9, five = count <= 5;
  if (tall) {
    const radius = Math.min(width * 0.231, height * 0.15), moon = Math.max(52, radius * (five ? 0.86 : 0.72)), side = (width / 2 - moon * 0.47 - 6) / radius;
    return {
      tall, radius, moon, centre: -0.06,
      rings: still ? flat((width / 2 - moon / 2 - 8) / radius, Math.min(2.45, (height * 0.4 - moon / 2) / radius))
        : five ? [{ rx: side * 0.8, rz: 2.1, tilt: 0.8, roll: -0.055 }, { rx: side * 0.84, rz: 2.2, tilt: 0.86, roll: 0.02 }]
          : [{ rx: side * 0.866, rz: 2.348, tilt: 0.86, roll: -0.055 }, { rx: side * 0.893, rz: 2.345, tilt: 0.94, roll: 0.01 }]
    };
  }
  // A low window, as a phone on its side, needs room for the names below the moons.
  if (height < 520) {
    const radius = height * 0.204, wide = Math.min(4.051, width * 0.43 / radius);
    return {
      tall, radius, moon: Math.max(48, radius * (five ? 0.7 : 0.6)), centre: 0.007,
      rings: still ? flat(wide, 1.62) : five ? [{ rx: 2.6, rz: 1.85, tilt: 0.46, roll: 0.03 }, { rx: Math.min(3.5, wide), rz: 2.1, tilt: 0.52, roll: 0.03 }]
        : [{ rx: 2.374, rz: 1.934, tilt: 0.416, roll: 0.044 }, { rx: wide, rz: 2.285, tilt: 0.556, roll: 0.045 }]
    };
  }
  const radius = Math.min(height * 0.214, width * 0.134);
  return {
    tall, radius, moon: radius * (five ? 0.66 : 0.54), centre: -0.038,
    rings: still ? flat(2.35, five ? 1.62 : 1.46) : five ? [{ rx: 1.95, rz: 1.72, tilt: 0.4, roll: 0.004 }, { rx: 2.82, rz: 2.27, tilt: 0.437, roll: 0.018 }]
      : [{ rx: 1.805, rz: 1.729, tilt: 0.405, roll: 0.004 }, { rx: 2.868, rz: 2.267, tilt: 0.429, roll: 0.018 }]
  };
}
