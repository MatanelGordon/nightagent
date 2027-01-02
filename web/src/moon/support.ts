// Which home this browser gets: the 3D orbit or the plain list. Nothing here imports three.js.
import type { MoonOptions, Stage, StageOptions } from './contracts';

export type Render = 'orbit' | 'plain';
export type Mode = { mode: Render; reason: string | null };

const SOFTWARE = /swiftshader|llvmpipe|softpipe|software/i;
const noGraphics = 'This browser has no 3D graphics, so this is the plain view.';
const slowGraphics = 'This browser draws 3D graphics slowly, so this is the plain view.';

export function renderMode(search: string, options: Pick<MoonOptions, 'plain'>, browser: Window = window): Mode {
  const asked = new URLSearchParams(search), force = asked.has('force');
  if (asked.has('nowebgl')) return { mode: 'plain', reason: noGraphics };
  if (options.plain) return { mode: 'plain', reason: null };
  let context: WebGL2RenderingContext | null = null;
  try {
    context = browser.document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: !force }) as WebGL2RenderingContext | null;
  } catch { context = null; }
  if (!context) return { mode: 'plain', reason: noGraphics };
  let software = false;
  try {
    const info = context.getExtension('WEBGL_debug_renderer_info');
    software = Boolean(info && SOFTWARE.test(String(context.getParameter(info.UNMASKED_RENDERER_WEBGL))));
  } catch { software = false; }
  try { context.getExtension('WEBGL_lose_context')?.loseContext(); } catch { /* the context was only a test */ }
  if (software && !force) return { mode: 'plain', reason: slowGraphics };
  return { mode: 'orbit', reason: null };
}

// The scene is another slice's file. Until it is merged the glob is empty and the home stays plain.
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

// The posters are there after the art slice has merged; a missing file gives a CSS moon.
const posters = import.meta.glob('./assets/poster-*.webp', { query: '?url', import: 'default', eager: true }) as Record<string, string>;
export const posterOf = (look: number): string | null => posters[`./assets/poster-${look}.webp`] ?? null;
