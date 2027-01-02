// Which home this browser gets: the 3D orbit or the plain list. Nothing here imports three.js.
import { probeWebgl } from '../lib/webgl';
import type { MoonOptions, Stage, StageOptions } from './contracts';
import type { Transmission } from './ui/transmission';

export type Render = 'orbit' | 'plain';
export type Mode = { mode: Render; reason: string | null };

const noGraphics = 'This browser has no 3D graphics, so this is the plain view.';
const slowGraphics = 'This browser draws 3D graphics slowly, so this is the plain view.';

export function renderMode(search: string, options: Pick<MoonOptions, 'plain'>, browser: Window = window): Mode {
  if (new URLSearchParams(search).has('nowebgl')) return { mode: 'plain', reason: noGraphics };
  if (options.plain) return { mode: 'plain', reason: null };
  const graphics = probeWebgl(search, browser);
  if (graphics === 'none') return { mode: 'plain', reason: noGraphics };
  if (graphics === 'slow') return { mode: 'plain', reason: slowGraphics };
  return { mode: 'orbit', reason: null };
}

// three.js comes with this file, so it is asked for only when the 3D view is shown.
const scenes = import.meta.glob('./scene/stage.ts') as Record<string, () => Promise<{ createStage: (options: StageOptions) => Promise<Stage> }>>;
export const unavailable = 'The 3D home is not available in this build.';

// The one seam: a test replaces `load` with a fake stage.
type Create = (options: StageOptions) => Promise<Stage>;
export const sceneSeam: { load: () => Promise<Create | null> } = {
  load: async () => {
    const loader = scenes['./scene/stage.ts'];
    return loader ? (await loader()).createStage : null;
  }
};

// A missing file gives a CSS moon.
const posters = import.meta.glob('./assets/poster-*.webp', { query: '?url', import: 'default', eager: true }) as Record<string, string>;
export const posterOf = (look: number): string | null => posters[`./assets/poster-${look}.webp`] ?? null;

// For browser tests, and only with ?force: what runs now.
type Running = { stage: Stage | null; transmission: Transmission | null };
export function testHook(part: Partial<Running>, browser: Window & { nightagentMoon?: Running } = window): void {
  if (!new URLSearchParams(browser.location.search).has('force')) return;
  browser.nightagentMoon = { stage: null, transmission: null, ...browser.nightagentMoon, ...part };
}
