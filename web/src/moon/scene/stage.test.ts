// The stage without a graphics card: three.js draws nothing, and the moon of each look comes when the test says so.
import { Mesh } from 'three';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { LookID, MoonWord, StageOptions } from '../contracts';
import { allMoons } from '../registry';
import { createStage } from './stage';
import { readTuning } from './tuning';

const arrivals = vi.hoisted(() => [] as Array<() => void>);

vi.mock('three', async (original) => ({
  ...await original<object>(),
  WebGLRenderer: class {
    capabilities = { getMaxAnisotropy: () => 1 };
    info = { memory: { geometries: 0, textures: 0 }, render: { calls: 0, triangles: 0 } };
    properties = { get: () => ({}) };
    setPixelRatio() {}
    getPixelRatio() { return 1; }
    setSize() {}
    render() {}
    dispose() {}
    forceContextLoss() {}
    getContext() { return { isContextLost: () => false }; }
  }
}));
vi.mock('./little', () => ({ createLittle: () => new Proxy({}, { get: () => () => undefined }) }));
vi.mock('./moon', async (original) => ({
  ...await original<object>(),
  createMoons: () => ({
    show: () => new Promise((done) => { arrivals.push(() => done({ kind: 'facets', mesh: new Mesh(), uniforms: {} })); }),
    dispose: () => undefined
  })
}));
vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} });

afterEach(() => { arrivals.length = 0; document.body.replaceChildren(); });

function start(room: HTMLElement, words: MoonWord[], look: LookID, still: boolean) {
  const gone = new AbortController();
  const options: StageOptions = {
    canvas: document.createElement('canvas'), room, words, look, still, tuning: readTuning(''), force: false, signal: gone.signal,
    onfront: () => undefined, onhot: () => undefined, onslow: () => undefined
  };
  return { gone, stage: createStage(options) };
}

describe('a stage that is let go while its moon is on its way', () => {
  it('leaves the buttons and the room to the stage that came after it', async () => {
    const room = document.createElement('div');
    Object.defineProperties(room, { clientWidth: { value: 1440 }, clientHeight: { value: 900 } });
    document.body.append(room);
    const words = allMoons.map(({ id, ring, icon, stone }) => ({ id, ring, icon, stone, element: room.appendChild(document.createElement('button')) }));
    const styles = () => [room, ...words.map((word) => word.element)].map((element) => element.style.cssText);

    const first = start(room, words, 2, false);
    first.gone.abort();
    expect(styles().join('')).toBe('');
    const second = start(room, words, 3, true);
    arrivals[1]();
    const stage = await second.stage;
    const placed = styles();
    expect(placed.every(Boolean)).toBe(true);

    arrivals[0]();
    const late = await first.stage;
    expect(await late.dispose()).toBeNull();
    expect(late.running()).toBe(false);
    expect(styles()).toEqual(placed);
    await stage.dispose();
    expect(styles().join('')).toBe('');
  });
});
