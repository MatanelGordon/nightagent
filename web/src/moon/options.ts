// What the owner can change in Moon mode, kept in this browser. still: null follows the system's reduced-motion setting.
// colour: for each look the step somebody chose in it. Nothing touches the browser until the store is first read.
import { get, writable } from 'svelte/store';
import type { ColourLevel, LookID, MoonOptions, PaceID } from './contracts';

const KEY = 'nightagent.moon';
const first: MoonOptions = { look: 2, still: null, nudge: true, plain: false, depth: 'simple', carve: 'normal', light: 'normal', speed: 'normal', colour: {} };
export const lookNames: Record<LookID, string> = { 1: 'Realistic', 2: 'Blue night', 3: 'Low poly' };

const oneOf = <T>(value: unknown, choices: readonly T[], otherwise: T): T => (choices as readonly unknown[]).includes(value) ? value as T : otherwise;
const looks = [1, 2, 3] as const, levels = ['off', 'soft', 'full'] as const;

// Each field on its own: what is not valid is dropped, and the rest is kept.
function clean(value: unknown): MoonOptions {
  const stored = (value && typeof value === 'object' && !Array.isArray(value) ? value : {}) as Record<string, unknown>;
  const colour: MoonOptions['colour'] = {};
  const given = stored.colour && typeof stored.colour === 'object' ? stored.colour as Record<string, unknown> : {};
  for (const look of looks) if ((levels as readonly unknown[]).includes(given[look])) colour[look] = given[look] as ColourLevel;
  return {
    look: oneOf(stored.look, looks, first.look),
    still: typeof stored.still === 'boolean' ? stored.still : null,
    nudge: typeof stored.nudge === 'boolean' ? stored.nudge : first.nudge,
    plain: typeof stored.plain === 'boolean' ? stored.plain : first.plain,
    depth: oneOf(stored.depth, ['simple', 'advanced'] as const, first.depth),
    carve: oneOf(stored.carve, ['soft', 'normal', 'deep'] as const, first.carve),
    light: oneOf(stored.light, ['side', 'normal', 'front'] as const, first.light),
    speed: oneOf<PaceID>(stored.speed, ['calm', 'normal', 'fast'], first.speed),
    colour
  };
}

function read(): MoonOptions {
  try { return clean(JSON.parse(localStorage.getItem(KEY) ?? 'null')); } catch { return clean(null); } // Private windows may refuse storage.
}

let loaded = false;
const load = (set: (value: MoonOptions) => void) => { if (!loaded) { loaded = true; set(read()); } };
const store = writable<MoonOptions>(clean(null), load);
export const moonOptions = store;

export function saveOptions(patch: Partial<MoonOptions>): void {
  const next = clean({ ...get(store), ...patch });
  store.set(next);
  try { localStorage.setItem(KEY, JSON.stringify(next)); } catch { /* The choice then lasts until the tab closes. */ }
}
