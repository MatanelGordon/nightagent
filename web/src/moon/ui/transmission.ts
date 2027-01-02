// The space transmission: a point becomes a line, and the line opens into the page. No word is on it: the title comes with the page.
// Every part is one animation over the same length, so a closing is the opening played backwards, and Esc in the middle only turns it around.
// Nothing is written into a style attribute: without its animations the layer is plain document flow again.
import { moments } from './timing';

export type Transmission = {
  /** Plays to the page. True at its end, false when it was turned around (or reset) on the way. */
  open(seconds: number): Promise<boolean>;
  /** Plays back to the moon, from wherever it is; from the whole page when nothing is playing. */
  close(seconds: number): Promise<boolean>;
  /** Jumps to the end of the way it is on. */
  finish(): void;
  /** Takes every animation away. Call it when the page has arrived and when it has left. */
  reset(): void;
  /** 0 is the moon, 1 the page. */
  progress(): number;
  /** Stops at that point, for pictures and browser tests. */
  seek(at: number): void;
};
type Animate = Element['animate'];
type Way = 'open' | 'close';
/** From one moment to another, a number goes from its last value to this one. */
type Step = { during: readonly [number, number]; to: number; ease?: (part: number) => number };
type Track = { element: Element; frames: Keyframe[] };

const LENGTH = 1000; // Each animation is one second long; the playback rate makes it as long as it should be.
const FADE = 0.18; // Seconds, at most, with reduced motion.
const SAMPLES = 32; // Keyframes of one curve. Between two of them the browser draws a straight line.

// The easings of the prototype (gsap's), by their names there.
const power2In = (p: number) => p ** 3;
const power2Out = (p: number) => 1 - (1 - p) ** 3;
const power3Out = (p: number) => 1 - (1 - p) ** 4;
const power1InOut = (p: number) => (p < 0.5 ? 2 * p * p : 1 - 2 * (1 - p) ** 2);
const expoOut = (p: number) => { const q = 1 - p; return 1 - (2 ** (10 * (q - 1)) * q + q ** 6 * (1 - q)); };

const round = (value: number) => Number(value.toFixed(5));

function valueAt(start: number, steps: Step[], at: number): number {
  let value = start;
  for (const { during: [from, until], to, ease } of steps) {
    if (at >= until) { value = to; continue; }
    if (at <= from) break;
    const part = (at - from) / (until - from);
    return value + (to - value) * (ease ? ease(part) : part);
  }
  return value;
}

/** The keyframes of numbers that follow their steps. All of them share the moments of every list. */
function curve(lists: Array<{ start: number; steps: Step[] }>, draw: (...values: number[]) => Keyframe): Keyframe[] {
  const times = new Set([0, 1]);
  for (const { during: [from, until], ease } of lists.flatMap((list) => list.steps)) {
    const pieces = ease ? SAMPLES : 1;
    for (let i = 0; i <= pieces; i++) times.add(round(from + ((until - from) * i) / pieces));
  }
  return [...times].sort((a, b) => a - b).map((offset) => ({ offset, ...draw(...lists.map(({ start, steps }) => round(valueAt(start, steps, offset)))) }));
}
const fade = (start: number, steps: Step[]) => curve([{ start, steps }], (opacity) => ({ opacity }));

// Half of the height of the opening, in per cent of the window.
const gap = { start: 0, steps: [{ during: moments.widen, to: 4, ease: power2In }, { during: moments.expand, to: 50, ease: expoOut }] satisfies Step[] };
const clip = (least: string) => curve([gap], (open) => ({ clipPath: least && open < 50 ? `inset(calc(${round(50 - open)}% - ${least}) 0)` : `inset(${round(50 - open)}% 0)` }));
const edge = (sign: 1 | -1) => curve([gap], (open) => ({ transform: `translateY(${round(sign * open)}%)` }));

function tracksOf(layer: HTMLElement, app: Element | null, frame: Element): Track[] {
  const inside = layer.contains(frame), [widen] = moments.widen;
  const all = (selector: string, frames: Keyframe[]): Track[] => [...frame.querySelectorAll(selector)].map((element) => ({ element, frames }));
  const [top, bottom] = frame.querySelectorAll('.tx-edge');
  const edges: Array<[Element | undefined, 1 | -1]> = [[top, -1], [bottom, 1]];
  // The page is invisible until the last part, its title neither. Its background is what the line opens, so its parts fade and not the layer.
  // They come in from 2 % too high, all of them measured from the middle of the window.
  const parts = [...layer.children].filter((element) => !element.contains(frame));
  return [
    // A frame inside the layer is cut by it. Two pixels stay open, so the line is seen there too.
    { element: layer, frames: clip(inside ? '1px' : '') },
    ...(app ? [{ element: app, frames: curve([{ start: 1, steps: [{ during: moments.hush, to: 0 }] }], (names) => ({ '--names': names })) }] : []),
    ...all('.tx-line', fade(0, [{ during: moments.point, to: 1 }, { during: moments.widen, to: 0 }])),
    ...all('.tx-line', curve(
      [{ start: 0.04, steps: [{ during: moments.draw, to: 1, ease: power3Out }] }, { start: 1.8, steps: [{ during: moments.draw, to: 1, ease: power3Out }] }],
      (x, y) => ({ transform: `scale(${x}, ${y})` })
    )),
    ...all('.tx-signal', clip('')),
    ...all('.tx-signal', fade(0, [{ during: [widen - 0.01, widen], to: 1 }, { during: moments.clear, to: 0, ease: power1InOut }])),
    // Small steps at low contrast: nothing here flashes.
    ...all('.tx-noise', [
      { offset: 0, backgroundPosition: '0px 0px' }, { offset: widen, backgroundPosition: '0px 0px', easing: 'steps(8)' },
      { offset: widen + 0.5, backgroundPosition: '300px 200px' }, { offset: 1, backgroundPosition: '300px 200px' }
    ]),
    ...all('.tx-edge', fade(0, [{ during: [widen, widen + 0.04], to: 1 }, { during: [0.68, 0.82], to: 0 }])),
    ...edges.flatMap(([element, sign]) => (element ? [{ element, frames: edge(sign) }] : [])),
    ...parts.map((element) => ({ element, frames: fade(0, [{ during: moments.page, to: 1, ease: power2Out }]) })),
    ...parts.map((element) => {
      const middle = layer.clientHeight / 2 + layer.scrollTop - ((element as HTMLElement).offsetTop || 0);
      const transformOrigin = `50% ${middle}px`;
      return { element, frames: curve([{ start: 1.02, steps: [{ during: moments.page, to: 1, ease: power2Out }] }], (y) => ({ transform: `scale(1, ${y})`, transformOrigin })) };
    })
  ];
}

/** animate is for tests only: jsdom has no Web Animations API. reduced: the owner's own choice, in place of the system's. */
export function createTransmission(layer: HTMLElement, { animate, reduced: asked }: { animate?: Animate; reduced?: () => boolean } = {}): Transmission {
  let playing: Animation[] = [];
  let plain = false; // Only the layer fades: reduced motion, or there is no frame.
  let way: Way = 'open';
  let waiting: Array<(arrived: boolean) => void> = [];

  const reduced = asked ?? (() => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches);
  const progress = () => (playing.length ? Math.min(1, Math.max(0, Number(playing[0].currentTime ?? 0) / LENGTH)) : 0);
  const answer = (arrived: boolean) => { const all = waiting; waiting = []; for (const resolve of all) resolve(arrived); };
  const cancel = () => { for (const one of playing) { one.onfinish = null; one.cancel(); } playing = []; };
  const put = (at: number) => { for (const one of playing) one.currentTime = at * LENGTH; };

  // The animations of now, stopped at this point. They are made again when reduced motion was turned on or off in between.
  function build(at: number): void {
    const app = layer.closest('.moon-app'), frame = layer.querySelector('.tx') ?? app?.querySelector('.tx') ?? null;
    const fades = reduced() || !frame;
    if (playing.length && fades === plain) return;
    cancel();
    plain = fades;
    const start: Animate | undefined = animate ?? layer.animate;
    if (!start) return;
    const tracks = plain || !frame ? [{ element: layer, frames: fade(0, [{ during: [0, 1], to: 1 }]) }] : tracksOf(layer, app, frame);
    playing = tracks.map(({ element, frames }) => start.call(element, frames, { duration: LENGTH, fill: 'both' }));
    for (const one of playing) one.pause();
    put(at);
    playing[0].onfinish = () => answer(true);
  }

  function play(next: Way, seconds: number): Promise<boolean> {
    if (next !== way) answer(false);
    way = next;
    // At rest after a reset the way begins at its beginning. So does an opening that has already arrived.
    const from = playing.length ? progress() : next === 'open' ? 0 : 1;
    build(from);
    if (!playing.length || (next === 'close' && from === 0)) { answer(true); return Promise.resolve(true); }
    const rate = 1 / Math.max(0.001, reduced() ? Math.min(seconds, FADE) : seconds);
    for (const one of playing) { one.playbackRate = next === 'open' ? rate : -rate; one.play(); }
    return new Promise((resolve) => { waiting.push(resolve); });
  }

  return {
    open: (seconds) => play('open', seconds),
    close: (seconds) => play('close', seconds),
    finish() {
      if (!playing.length) return;
      for (const one of playing) { one.pause(); one.currentTime = way === 'open' ? LENGTH : 0; }
      answer(true);
    },
    reset() { cancel(); way = 'open'; answer(false); },
    progress,
    seek(at) {
      const point = Math.min(1, Math.max(0, at));
      build(point);
      for (const one of playing) one.pause();
      put(point);
    }
  };
}
