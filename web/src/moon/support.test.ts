import { describe, expect, it } from 'vitest';
import { renderMode } from './support';

type Fake = { context: unknown; renderer?: string; throws?: boolean };
function browser({ context, renderer, throws }: Fake): { window: Window; asked: unknown[] } {
  const asked: unknown[] = [];
  const gl = context === 'gl' ? {
    getExtension: (name: string) => (name === 'WEBGL_debug_renderer_info' && renderer ? { UNMASKED_RENDERER_WEBGL: 1 } : name === 'WEBGL_lose_context' ? { loseContext() { asked.push('lost'); } } : null),
    getParameter: () => renderer
  } : null;
  const window = { document: { createElement: () => ({ getContext: (kind: string, options: unknown) => { asked.push([kind, options]); if (throws) throw new Error('no'); return gl; } }) } } as unknown as Window;
  return { window, asked };
}
const plain = { plain: false };

describe('renderMode', () => {
  it('gives the orbit when WebGL 2 works on real graphics', () => {
    const { window, asked } = browser({ context: 'gl', renderer: 'NVIDIA GeForce' });
    expect(renderMode('', plain, window)).toEqual({ mode: 'orbit', reason: null });
    expect(asked[0]).toEqual(['webgl2', { failIfMajorPerformanceCaveat: true }]);
    expect(asked).toContain('lost');
  });
  it('gives the plain view for ?nowebgl, without touching a canvas', () => {
    const { window, asked } = browser({ context: 'gl' });
    const result = renderMode('?nowebgl', plain, window);
    expect(result.mode).toBe('plain');
    expect(result.reason).toMatch(/no 3D graphics/);
    expect(asked).toEqual([]);
  });
  it('gives the plain view for the option, with no reason to give', () => {
    expect(renderMode('', { plain: true }, browser({ context: 'gl' }).window)).toEqual({ mode: 'plain', reason: null });
  });
  it('gives the plain view when there is no WebGL 2 or the call throws', () => {
    expect(renderMode('', plain, browser({ context: null }).window).mode).toBe('plain');
    expect(renderMode('', plain, browser({ context: null, throws: true }).window).mode).toBe('plain');
  });
  it('refuses a software renderer with one sentence, unless ?force', () => {
    for (const renderer of ['Google SwiftShader', 'llvmpipe (LLVM 15)']) {
      const result = renderMode('', plain, browser({ context: 'gl', renderer }).window);
      expect(result.mode).toBe('plain');
      expect(result.reason).toMatch(/slowly.*plain view\.$/);
      expect(renderMode('?force', plain, browser({ context: 'gl', renderer }).window)).toEqual({ mode: 'orbit', reason: null });
    }
  });
  it('lets ?force ask for software WebGL', () => {
    const { window, asked } = browser({ context: 'gl', renderer: 'SwiftShader' });
    renderMode('?force', plain, window);
    expect(asked[0]).toEqual(['webgl2', { failIfMajorPerformanceCaveat: false }]);
  });
});
