// How long the transmission takes, and what happens when. Plain numbers, so timing.test.ts can check them.
import type { Pace, PaceID } from '../contracts';

// Seconds. first: the first page of a visit. later: every page after it. close: back to the moon.
const normal: Pace = { first: 0.8, later: 0.5, close: 0.35 };
const faster = (times: Pace, factor: number): Pace => ({ first: times.first / factor, later: times.later / factor, close: times.close / factor });
export const paces: Record<PaceID, Pace> = { calm: { first: 1.5, later: 1.5, close: 0.8 }, normal, fast: faster(normal, 1.5) }; // calm: as long as version 4
// speed: a factor on Normal from the address (?speed=1.5 is faster). It goes before the step of the panel.
export const paceOf = (step: PaceID | string | null | undefined, speed: number | null = null): Pace => (speed ? faster(normal, speed) : Object.hasOwn(paces, step ?? '') ? paces[step as PaceID] : normal);

// The moments of one opening: from, to, as parts of its whole length. Closing is the same backwards.
export const moments = {
  fall: [0, 0.22],      // the pressed moon falls into the middle and its name fades (scene/stage.ts, moon.css)
  hush: [0, 0.12],      // no name of the home is left when the line begins
  point: [0.15, 0.19],  // a point of light
  draw: [0.16, 0.4],    // it is drawn out to a line over the whole width
  widen: [0.36, 0.44],  // the line becomes a narrow opening
  expand: [0.44, 1],    // and the opening the whole window
  clear: [0.55, 0.88],  // the signal in it fades
  page: [0.79, 1]       // the page with its title comes in: the last third of the widening and the expanding
} as const satisfies Record<string, readonly [number, number]>;
