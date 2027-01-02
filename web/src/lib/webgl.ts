// One question for the Moon home and the sheep page: can this browser draw WebGL 2 at a useful speed?
// `?nowebgl` says no without asking, and `?force` accepts software drawing. Nothing here imports three.js.
export type Graphics = 'none' | 'slow' | 'fast';

const SOFTWARE = /swiftshader|llvmpipe|softpipe|software/i;

export function probeWebgl(search: string, browser: Window = window): Graphics {
  const asked = new URLSearchParams(search), force = asked.has('force');
  if (asked.has('nowebgl')) return 'none';
  let context: WebGL2RenderingContext | null = null;
  try {
    context = browser.document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: !force }) as WebGL2RenderingContext | null;
  } catch { context = null; }
  if (!context) return 'none';
  let software = false;
  try {
    const info = context.getExtension('WEBGL_debug_renderer_info');
    software = Boolean(info && SOFTWARE.test(String(context.getParameter(info.UNMASKED_RENDERER_WEBGL))));
  } catch { software = false; }
  try { context.getExtension('WEBGL_lose_context')?.loseContext(); } catch { /* the context was only a test */ }
  return software && !force ? 'slow' : 'fast';
}
