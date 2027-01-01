// Cuts a shape into stone: from a mask of an icon to the slopes, the heights and the shade of a groove. Plain numbers, no
// three.js and no DOM, and the same mask always gives the same stone (engrave.test.ts).

export const SIZE = 256;     // pixels of one map
export const EXTENT = 0.8;   // the map covers this much of the radius of a little moon to each side of its middle
const FAR = 1e20;

// Squared distance to the nearest pixel, one row or column at a time (Felzenszwalb and Huttenlocher).
function pass(grid: Float64Array, offset: number, step: number, length: number, f: Float64Array, v: Uint16Array, z: Float64Array): void {
  for (let q = 0; q < length; q++) f[q] = grid[offset + q * step];
  v[0] = 0; z[0] = -FAR; z[1] = FAR;
  for (let q = 1, k = 0; q < length; q++) {
    let s: number;
    do { const r = v[k]; s = (f[q] - f[r] + q * q - r * r) / (q - r) / 2; } while (s <= z[k] && --k > -1);
    v[++k] = q; z[k] = s; z[k + 1] = FAR;
  }
  for (let q = 0, k = 0; q < length; q++) { while (z[k + 1] < q) k++; const r = v[k]; grid[offset + q * step] = f[r] + (q - r) * (q - r); }
}

// Pixels to the edge of the mask: positive inside the shape, negative outside. Half-covered pixels count as half.
export function distances(mask: ArrayLike<number>, size: number): Float32Array {
  const outer = new Float64Array(size * size), inner = new Float64Array(size * size);
  const f = new Float64Array(size), v = new Uint16Array(size), z = new Float64Array(size + 1);
  for (let i = 0; i < mask.length; i++) {
    const a = mask[i] / 255;
    outer[i] = a === 1 ? 0 : a === 0 ? FAR : Math.max(0, 0.5 - a) ** 2;
    inner[i] = a === 1 ? FAR : a === 0 ? 0 : Math.max(0, a - 0.5) ** 2;
  }
  for (const grid of [outer, inner]) {
    for (let x = 0; x < size; x++) pass(grid, x, size, size, f, v, z);
    for (let y = 0; y < size; y++) pass(grid, y * size, 1, size, f, v, z);
  }
  return Float32Array.from(outer, (value, i) => Math.min(size, Math.sqrt(inner[i])) - Math.min(size, Math.sqrt(value)));
}

const step = (from: number, to: number, at: number): number => { const t = Math.max(0, Math.min(1, (at - from) / (to - from))); return t * t * (3 - 2 * t); };
const hash = (x: number, y: number): number => { let h = Math.imul(x, 374761393) + Math.imul(y, 668265263) | 0; h = Math.imul(h ^ h >>> 13, 1274126177); return ((h ^ h >>> 16) >>> 0) / 4294967296; };
// Smooth noise from 0 to 1: a chisel does not follow a ruler.
function rough(x: number, y: number): number {
  const x0 = Math.floor(x), y0 = Math.floor(y), u = step(0, 1, x - x0), v = step(0, 1, y - y0);
  return (hash(x0, y0) * (1 - u) + hash(x0 + 1, y0) * u) * (1 - v) + (hash(x0, y0 + 1) * (1 - u) + hash(x0 + 1, y0 + 1) * u) * v;
}

export const SLOPE = 0.34;   // the steepest step between two pixels that the map can hold, in depths of the groove
export const LIP = 0.25;     // room above the surface for the dust at the edge; heights go from -1 (floor) to LIP

export type Chisel = { bevel?: number; lip?: number; wobble?: number };

// bevel: pixels from the edge to the floor. lip: height of the dust that was thrown out. wobble: pixels the edge wanders.
// Answers RGBA bytes: slope to the right, slope downwards, height, light that reaches the place.
export function engrave(mask: ArrayLike<number>, size = SIZE, { bevel = 5.5, lip = 0.13, wobble = 0.9 }: Chisel = {}): Uint8Array {
  const away = distances(mask, size), height = new Float32Array(size * size), out = new Uint8Array(size * size * 4);
  for (let y = 0, i = 0; y < size; y++) for (let x = 0; x < size; x++, i++) {
    if (away[i] < -14) { away[i] = -14; continue; } // Far from the icon the stone is as it was.
    away[i] += (rough(x / 7, y / 7) - 0.5) * 2 * wobble + (rough(x / 2.6, y / 2.6) - 0.5) * wobble * 0.7;
    const d = away[i], chips = step(0, bevel, d) * (rough(x / 4, y / 4) - 0.5) * 0.16;
    height[i] = Math.max(-1, Math.min(LIP, -step(-1.2, bevel, d) + lip * Math.exp(-(((d + 4.2) / 2.6) ** 2)) + chips));
  }
  const byte = (value: number): number => Math.round(Math.max(0, Math.min(1, value)) * 254);
  for (let y = 0, i = 0; y < size; y++) for (let x = 0; x < size; x++, i++) {
    // Sobel: the slope from eight neighbours, without the stairs of two.
    const left = x ? -1 : 0, right = x < size - 1 ? 1 : 0, up = y ? i - size : i, down = y < size - 1 ? i + size : i;
    const a = height[up + left], b = height[up + right], c = height[down + left], d = height[down + right];
    const dx = (b + 2 * height[i + right] + d - a - 2 * height[i + left] - c) / 8, dy = (c + 2 * height[down] + d - a - 2 * height[up] - b) / 8;
    // A corner between wall and floor gets the least light of the sky.
    const depth = Math.max(0, -height[i]), corner = Math.exp(-Math.max(0, away[i] - bevel * 0.7) / 5);
    out[i * 4] = byte(0.5 + dx / SLOPE / 2); out[i * 4 + 1] = byte(0.5 + dy / SLOPE / 2); out[i * 4 + 2] = byte((height[i] + 1) / (1 + LIP)); out[i * 4 + 3] = byte(1 - depth * (0.52 + 0.26 * corner));
  }
  return out;
}
