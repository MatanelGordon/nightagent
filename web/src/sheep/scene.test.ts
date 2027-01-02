// The scene with a renderer that draws nothing: its loop, its presses, and what it gives back.
import type { Color, Object3D, Scene } from 'three';
import { Color as ThreeColor } from 'three';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSheepStage } from './scene';

const gl = vi.hoisted(() => ({ render: vi.fn(), dispose: vi.fn(), lose: vi.fn() }));
vi.mock('three', async (original) => ({
  ...await original<object>(),
  WebGLRenderer: class {
    info = { render: { calls: 0, triangles: 0 }, memory: { geometries: 0, textures: 0 } };
    render = gl.render;
    dispose = gl.dispose;
    forceContextLoss = gl.lose;
    setPixelRatio() {}
    setSize() {}
    getPixelRatio() { return 1; }
    getContext() { return { isContextLost: () => false }; }
  }
}));

let frames: Map<number, FrameRequestCallback>;
let now = 0;
const disconnect = vi.fn();
function step(ms: number) {
  now += ms;
  const due = [...frames.values()];
  frames.clear();
  due.forEach((call) => call(now));
}
function stageOf(still = false) {
  const canvas = document.createElement('canvas');
  Object.defineProperties(canvas, { clientWidth: { value: 1000 }, clientHeight: { value: 600 } });
  canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: 1000, height: 600 }) as DOMRect;
  const onpress = vi.fn();
  const press = (clientX: number, clientY: number) => canvas.dispatchEvent(new MouseEvent('pointerdown', { clientX, clientY }));
  return { stage: createSheepStage({ canvas, still, onpress }), onpress, press };
}
const flattest = () => Math.min(...(gl.render.mock.lastCall![0] as Object3D).children.filter((thing) => thing.type === 'Group').map((thing) => thing.scale.y));

let resized: (() => void) | undefined;

describe('the scene of the sheep', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    frames = new Map();
    now = 1000;
    let id = 0;
    vi.stubGlobal('requestAnimationFrame', (call: FrameRequestCallback) => { frames.set(++id, call); return id; });
    vi.stubGlobal('cancelAnimationFrame', (frame: number) => { frames.delete(frame); });
    resized = undefined;
    vi.stubGlobal('ResizeObserver', class { constructor(call: () => void) { resized = call; } observe() {} disconnect = disconnect; });
  });
  afterEach(() => vi.unstubAllGlobals());

  it('draws frame after frame, nothing while it is paused, and goes on', () => {
    const { stage } = stageOf();
    gl.render.mockClear();
    step(16); step(16);
    expect(gl.render).toHaveBeenCalledTimes(2);
    stage.pause(true);
    expect(frames.size).toBe(0);
    step(16);
    expect(gl.render).toHaveBeenCalledTimes(2);
    stage.pause(false);
    step(16);
    expect(gl.render).toHaveBeenCalledTimes(3);
    stage.dispose();
  });

  it('reads a colour in any CSS form through a canvas, since three.js knows only some', () => {
    const pixel = [2, 4, 2, 255];
    vi.stubGlobal('getComputedStyle', () => ({ getPropertyValue: (name: string) => (name === '--color-ink-950' ? 'oklch(0.15 0.02 260)' : '') }));
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(((kind: string) => kind === '2d'
      ? { fillStyle: '', fillRect() {}, getImageData: () => ({ data: pixel }) }
      : null) as never);
    const { stage } = stageOf();
    step(16);
    const sky = (gl.render.mock.lastCall![0] as Scene).background as Color;
    expect(sky.getHexString()).toBe(new ThreeColor('rgb(2, 4, 2)').getHexString());
    stage.dispose();
    vi.restoreAllMocks();
  });

  it('draws again at once when the size changes, since setSize empties the canvas', () => {
    const { stage } = stageOf();
    step(16);
    gl.render.mockClear();
    resized?.();
    expect(gl.render).toHaveBeenCalledTimes(1);
    stage.dispose();
  });

  it('asks for no frame when it stands still', () => {
    const { stage } = stageOf(true);
    expect(gl.render).toHaveBeenCalled();
    expect(frames.size).toBe(0);
    stage.dispose();
  });

  it('squashes a pressed sheep for a moment', () => {
    const { stage } = stageOf();
    step(16);
    stage.press(0);
    step(100); step(100);
    expect(flattest()).toBeLessThan(0.76); // the crouch of a jump alone goes down to 0.75 only at its lowest point
    step(100); step(100); step(100);
    const rest = flattest();
    expect(rest).toBeGreaterThan(0.76);
    expect(() => stage.press(5)).toThrow(RangeError);
    stage.dispose();
  });

  it('tells which sheep a press hits, and nothing for the sky', () => {
    const { stage, onpress, press } = stageOf();
    press(500, 5);
    expect(onpress).not.toHaveBeenCalled();
    for (let x = 0; x <= 1000; x += 20) for (const y of [300, 400, 460]) press(x, y);
    const hit = new Set(onpress.mock.calls.map(([index]) => index as number));
    expect(hit.size).toBeGreaterThan(1);
    hit.forEach((index) => expect([0, 1, 2, 3, 4]).toContain(index));
    stage.dispose();
  });

  it('gives back the frame, the listeners, the renderer and its context, once', () => {
    const { stage, onpress, press } = stageOf();
    const scene = gl.render.mock.lastCall![0] as Object3D;
    const disposed = vi.fn();
    let parts = 0;
    scene.traverse((thing) => {
      const geometry = (thing as unknown as { geometry?: { addEventListener(name: string, call: () => void): void } }).geometry;
      if (geometry) { parts++; geometry.addEventListener('dispose', () => disposed(geometry)); }
    });
    stage.dispose();
    stage.dispose();
    expect(frames.size).toBe(0);
    expect(disconnect).toHaveBeenCalledOnce();
    expect(gl.dispose).toHaveBeenCalledOnce();
    expect(gl.lose).toHaveBeenCalledOnce();
    expect(disposed).toHaveBeenCalledTimes(parts);
    for (let x = 0; x <= 1000; x += 20) press(x, 400);
    expect(onpress).not.toHaveBeenCalled();
  });
});
