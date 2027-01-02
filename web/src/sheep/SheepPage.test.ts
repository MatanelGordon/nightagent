// The page with its scene: what it tells the scene, and that it leaves nothing behind. open.test.ts has the page itself.
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SheepPage from './SheepPage.svelte';

type Options = { canvas: HTMLCanvasElement; still: boolean; onpress(index: number): void };
const stage = vi.hoisted(() => ({ press: vi.fn(), mood: vi.fn(), pause: vi.fn(), dispose: vi.fn() }));
const create = vi.hoisted(() => vi.fn());
vi.mock('./scene.ts', () => ({ createSheepStage: create }));

const media = (reduce: boolean) => vi.stubGlobal('matchMedia', (query: string) => ({ matches: reduce && query.includes('reduce') }));
const flat = () => screen.queryByRole('img', { name: /Sheep jumping a fence/ });
const settled = () => new Promise((done) => setTimeout(done, 30));
function hide(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event('visibilitychange'));
}
async function withScene() {
  const view = render(SheepPage, { onclose: () => undefined });
  await waitFor(() => expect(create).toHaveBeenCalledOnce());
  return { ...view, options: create.mock.calls[0][0] as Options };
}

describe('the sheep page with its scene', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    create.mockReset().mockReturnValue(stage);
    window.history.replaceState(null, '', '/');
    media(false);
    vi.stubGlobal('WebGL2RenderingContext', class {});
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ getExtension: () => null } as never);
  });
  afterEach(() => { Reflect.deleteProperty(document, 'hidden'); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

  it('makes a sheep angrier and lets it hop, pressed in the scene or by its button', async () => {
    const { options } = await withScene();
    expect(options.canvas).toBe(document.querySelector('canvas'));
    options.onpress(2);
    expect(await screen.findByRole('button', { name: 'Sheep 3, awake' })).toBeInTheDocument();
    expect(stage.mood).toHaveBeenLastCalledWith(2, 1);
    expect(stage.press.mock.calls).toEqual([[2]]);
    await fireEvent.click(screen.getByRole('button', { name: 'Sheep 3, awake' }));
    expect(stage.mood).toHaveBeenLastCalledWith(2, 2);
    expect(stage.press.mock.calls).toEqual([[2], [2]]);
  });

  it('starts the count only when the scene exists', async () => {
    const begun = vi.spyOn(window, 'setInterval');
    const counters = () => begun.mock.calls.filter(([, wait]) => wait === 250).length;
    let before = -1;
    create.mockImplementation(() => { before = counters(); return stage; });
    await withScene();
    expect(before).toBe(0);
    expect(counters()).toBe(1);
  });

  it('pauses the scene in a hidden tab, and goes on after it', async () => {
    await withScene();
    hide(true);
    expect(stage.pause).toHaveBeenLastCalledWith(true);
    hide(false);
    expect(stage.pause).toHaveBeenLastCalledWith(false);
  });

  it('gives back the scene, every timer and its listener when it closes', async () => {
    const begun = vi.spyOn(window, 'setInterval'), ended = vi.spyOn(window, 'clearInterval');
    const { unmount } = await withScene();
    const timers = begun.mock.results.map((result) => result.value);
    expect(timers.length).toBeGreaterThanOrEqual(2); // the moods and the count
    unmount();
    const cleared = ended.mock.calls.map(([id]) => id);
    timers.forEach((id) => expect(cleared).toContain(id));
    expect(stage.dispose).toHaveBeenCalledOnce();
    stage.pause.mockClear();
    hide(true);
    expect(stage.pause).not.toHaveBeenCalled();
  });

  it('makes no scene when it was closed before the scene came', async () => {
    render(SheepPage, { onclose: () => undefined }).unmount();
    await settled();
    expect(create).not.toHaveBeenCalled();
  });

  it('draws the flat view when the scene fails', async () => {
    create.mockImplementation(() => { throw new Error('no context'); });
    await withScene();
    await waitFor(() => expect(flat()).not.toBeNull());
    expect(document.querySelector('canvas')).toBeNull();
  });

  it.each([
    ['?nowebgl', () => window.history.replaceState(null, '', '/?nowebgl')],
    ['reduced motion', () => media(true)],
    ['a browser without WebGL 2', () => vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(null)]
  ])('asks for no scene with %s', async (_, prepare) => {
    prepare();
    render(SheepPage, { onclose: () => undefined });
    await settled();
    expect(flat()).not.toBeNull();
    expect(create).not.toHaveBeenCalled();
  });

  describe('with a software renderer', () => {
    const software = () => vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue({
      getExtension: (name: string) => (name === 'WEBGL_debug_renderer_info' ? { UNMASKED_RENDERER_WEBGL: 1 } : null),
      getParameter: () => 'Google SwiftShader'
    } as never);

    it('draws the flat view without ?force', async () => {
      software();
      render(SheepPage, { onclose: () => undefined });
      await settled();
      expect(flat()).not.toBeNull();
      expect(document.querySelector('canvas')).toBeNull();
      expect(create).not.toHaveBeenCalled();
    });

    it('draws the scene with ?force', async () => {
      window.history.replaceState(null, '', '/?force');
      software();
      await withScene();
      expect(document.querySelector('canvas')).not.toBeNull();
      expect(flat()).toBeNull();
    });
  });
});
