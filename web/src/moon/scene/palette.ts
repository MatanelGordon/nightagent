// The stones of the little moons. A page says which one it has (registry.ts), not a place on a ring, so a moon keeps its
// colour when the order changes. Tints of minerals, not paint: palette.test.ts checks that they stay apart, also for the
// common kinds of colour blindness. Four moons use the first four, five use all.
import type { ColourLevel, LookID, Stone } from '../contracts';

export const stones: Record<Stone, string> = {
  ice: '#9fd3f1', moss: '#879e4c', sand: '#e6cc80', ember: '#a05130',
  amethyst: '#7866b8' // Projects: a deeper violet, farther from ice and, without red and green, from moss
};
// How much of the colour is left; the rest is grey of the same brightness.
export const levels: Record<ColourLevel, number> = { off: 0, soft: 0.6, full: 1 };
export const usual: Record<LookID, ColourLevel> = { 1: 'soft', 2: 'full', 3: 'soft' }; // for each look, until somebody chooses
export const levelOf = (chosen: string | null | undefined, look: LookID): ColourLevel => (Object.hasOwn(levels, chosen ?? '') ? chosen as ColourLevel : usual[look]);

type Colour = [number, number, number];

const MIDDLE = 0.85; // this bright, a stone is as bright as the grey rock. Most are darker on purpose: a strong sun bleaches pale stone
export const linear = (hex: string): Colour => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)) as Colour;
export const brightness = (c: readonly number[]): number => c[0] * 0.2126 + c[1] * 0.7152 + c[2] * 0.0722;
const hex = (c: readonly number[]): string => `#${c.map((v) => Math.round(255 * (v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055)).toString(16).padStart(2, '0')).join('')}`;
const mixed = (stone: Stone, level: ColourLevel): Colour => { const c = linear(stones[stone]), grey = brightness(c); return c.map((v) => grey + (v - grey) * levels[level]) as Colour; };

export const stoneOf = (stone: Stone, level: ColourLevel): string => hex(mixed(stone, level));                       // for CSS
export const tintOf = (stone: Stone, level: ColourLevel): Colour => mixed(stone, level).map((v) => v / MIDDLE) as Colour; // for the shader: times the grey of the rock
