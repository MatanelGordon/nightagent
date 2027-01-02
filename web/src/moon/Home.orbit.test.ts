// The home in the orbit view, with a fake stage in place of the three.js one.
import { fireEvent, render, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { MoonFacts, Stage, StageOptions } from './contracts';
import Home from './Home.svelte';
import { moonFacts } from './facts';
import { saveOptions } from './options';
import { allMoons } from './registry';
import { sceneSeam } from './support';

type Fake = Record<keyof Stage, ReturnType<typeof vi.fn>>;
const names = ['setLook', 'tune', 'touch', 'push', 'drag', 'lean', 'grab', 'point', 'at', 'near', 'press', 'focus', 'front', 'depart', 'arrive', 'release', 'pause', 'running', 'stats', 'moons', 'dispose'] as const;
let stages: Array<{ options: StageOptions; stage: Fake }> = [];
const load = vi.fn(async () => async (options: StageOptions) => {
  const stage = Object.fromEntries(names.map((name) => [name, vi.fn()])) as Fake;
  stage.setLook.mockResolvedValue(undefined);
  stage.dispose.mockResolvedValue({ geometries: 0, textures: 0 });
  stages.push({ options, stage });
  return stage as unknown as Stage;
});
const real = sceneSeam.load;
const hooks = () => ({ onopen: vi.fn(), onwarm: vi.fn(), ongear: vi.fn(), onlogo: null });
const last = () => stages.at(-1)!;
const tabHidden = (hidden: boolean) => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event('visibilitychange'));
};

async function mount(extra: Record<string, unknown> = {}) {
  const view = render(Home, { pages: allMoons, facts: moonFacts(null), covered: false, ...hooks(), ...extra });
  const root = view.container.querySelector<HTMLElement>('.moon-home')!;
  await waitFor(() => expect(root.dataset.view).toBe('orbit'));
  return { ...view, root };
}

beforeEach(() => {
  stages = [];
  load.mockClear();
  sceneSeam.load = load;
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ getExtension: () => null } as never);
  saveOptions({ look: 2, plain: false, still: null, light: 'normal' });
});
afterEach(() => {
  sceneSeam.load = real;
  vi.restoreAllMocks();
  Reflect.deleteProperty(document, 'hidden');
  Reflect.deleteProperty(window, 'nightagentMoon');
  history.replaceState(null, '', '/');
});

describe('the stage of the home', () => {
  it('gets the real buttons, each with a line for its hint also when that is empty', async () => {
    await mount();
    const { options } = last();
    expect(options.words.map((word) => word.id)).toEqual(allMoons.map((page) => page.id));
    for (const { element } of options.words) for (const part of ['.word-moon', '.word-name', '.word-hint']) expect(element.querySelector(part)).not.toBeNull();
    expect(options.canvas.isConnected).toBe(true);
    expect(options).toMatchObject({ look: 2, still: false, force: false });
  });

  it('marks the moon in front and the one under the pointer', async () => {
    const { root } = await mount();
    last().options.onfront('logs');
    last().options.onhot('runs');
    await waitFor(() => expect(root.querySelector('[data-moon="logs"]')).toHaveClass('front'));
    expect(root.querySelector('[data-moon="runs"]')).toHaveClass('hot');
  });

  it('pauses in a hidden tab and under a page, and goes on only when neither is so', async () => {
    const { rerender } = await mount();
    const { pause } = last().stage;
    await waitFor(() => expect(pause).toHaveBeenLastCalledWith(false));
    tabHidden(true);
    await waitFor(() => expect(pause).toHaveBeenLastCalledWith(true));
    await rerender({ covered: true });
    tabHidden(false);
    await rerender({});
    expect(pause).toHaveBeenLastCalledWith(true);
    await rerender({ covered: false });
    expect(pause).toHaveBeenLastCalledWith(false);
  });

  it('pauses while the sheep page is open over it, and goes on after', async () => {
    const { rerender } = await mount();
    const { pause } = last().stage;
    await waitFor(() => expect(pause).toHaveBeenLastCalledWith(false));
    await rerender({ asleep: true });
    expect(pause).toHaveBeenLastCalledWith(true);
    await rerender({ asleep: false });
    expect(pause).toHaveBeenLastCalledWith(false);
  });

  it('leaves the orbit alone while the logo is pressed, and a long press there opens the sheep', async () => {
    const onsheep = vi.fn();
    const { getByRole } = await mount({ onlogo: vi.fn(), onsheep });
    const { grab, drag } = last().stage;
    const logo = getByRole('button', { name: 'NightAgent' });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      const init = { bubbles: true, isPrimary: true, pointerId: 1, pointerType: 'mouse', button: 0 };
      logo.dispatchEvent(new PointerEvent('pointerdown', { ...init, clientX: 10, clientY: 10 }));
      logo.dispatchEvent(new PointerEvent('pointermove', { ...init, clientX: 17, clientY: 10 })); // past a drag of the orbit, within the slop of a press
      vi.advanceTimersByTime(600);
      window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1 }));
    } finally {
      vi.useRealTimers();
    }
    expect(onsheep).toHaveBeenCalledOnce();
    expect(grab).not.toHaveBeenCalled();
    expect(drag).not.toHaveBeenCalled();
  });

  it('is given back when the home goes', async () => {
    const { unmount } = await mount();
    unmount();
    expect(last().stage.dispose).toHaveBeenCalledOnce();
  });

  it('follows the options: keys 1, 2 and 3 choose the look, the light is tuned', async () => {
    await mount();
    const { setLook, tune } = last().stage;
    for (const key of ['1', '3', '2']) {
      await fireEvent.keyDown(document.body, { key });
      await waitFor(() => expect(setLook).toHaveBeenLastCalledWith(Number(key)));
    }
    saveOptions({ light: 'side' });
    await waitFor(() => expect(tune.mock.lastCall?.[0].sun).toEqual([-0.86, 0.36, 0.3]));
    expect(stages).toHaveLength(1);
  });

  it('is made again on a new canvas when the motion is switched, and the old one is given back', async () => {
    const { root } = await mount();
    const before = last();
    saveOptions({ still: true });
    await waitFor(() => expect(stages).toHaveLength(2));
    await waitFor(() => expect(root.dataset.view).toBe('orbit'));
    expect(before.stage.dispose).toHaveBeenCalledOnce();
    expect(last().options.still).toBe(true);
    expect(last().options.canvas).not.toBe(before.options.canvas);
    expect(last().options.canvas.isConnected).toBe(true);
    expect(root.dataset.motion).toBe('still');
  });

  it('lets go of a stage that is still on its way before the next one is made, and when the home goes', async () => {
    const order: string[] = [];
    const signals: AbortSignal[] = [];
    sceneSeam.load = async () => (options: StageOptions) => {
      const mine = signals.push(options.signal);
      order.push(`made ${mine}`);
      options.signal.addEventListener('abort', () => order.push(`let go ${mine}`));
      return new Promise<Stage>(() => undefined);
    };
    const { unmount } = render(Home, { pages: allMoons, facts: moonFacts(null), covered: false, ...hooks() });
    await waitFor(() => expect(signals).toHaveLength(1));
    saveOptions({ still: true });
    await waitFor(() => expect(signals).toHaveLength(2));
    expect(order).toEqual(['made 1', 'let go 1', 'made 2']);
    unmount();
    expect(order.at(-1)).toBe('let go 2');
  });

  it('turns to the plain view with the reason when the device is too slow', async () => {
    const { root, findByText } = await mount();
    last().options.onslow('This device draws the 3D moon too slowly.');
    expect(await findByText('This device draws the 3D moon too slowly.')).toHaveAttribute('role', 'status');
    expect(root.dataset.view).toBe('plain');
    expect(last().stage.dispose).toHaveBeenCalledOnce();
    expect(stages).toHaveLength(1);
  });

  it('keeps the slow 3D view with ?force, which accepts software graphics', async () => {
    history.replaceState(null, '', '/?force');
    const { root } = await mount();
    last().options.onslow('This device draws the 3D moon too slowly.');
    await new Promise((done) => setTimeout(done, 20));
    expect(root.dataset.view).toBe('orbit');
    expect(last().stage.dispose).not.toHaveBeenCalled();
    expect((window as unknown as { nightagentMoon: { stage: unknown } }).nightagentMoon.stage).toBe(last().stage);
  });

  it('keeps its stage while a page opens and closes: the address changes, the stage only rests', async () => {
    history.replaceState(null, '', '/?ui=moon&force');
    const { rerender } = await mount();
    const { stage } = last();
    history.replaceState(null, '', '/?ui=moon&force&page=logs&tab=live#logs');
    await rerender({ covered: true, pages: [...allMoons], facts: moonFacts(null) });
    await waitFor(() => expect(stage.pause).toHaveBeenLastCalledWith(true));
    history.replaceState(null, '', '/?ui=moon&force');
    await rerender({ covered: false, pages: [...allMoons] });
    await waitFor(() => expect(stage.pause).toHaveBeenLastCalledWith(false));
    expect(stages).toHaveLength(1);
    expect(stage.dispose).not.toHaveBeenCalled();
    expect((window as unknown as { nightagentMoon: { stage: unknown } }).nightagentMoon.stage).toBe(stage);
  });

  it('tries once more after a lost context, and the second loss within a minute gives the plain view', async () => {
    const { root, findByText } = await mount();
    const reason = 'The graphics card stopped the 3D view.';
    const first = last().options.canvas;
    last().options.onslow(reason, true);
    await waitFor(() => expect(stages).toHaveLength(2));
    await waitFor(() => expect(root.dataset.view).toBe('orbit'));
    expect(last().options.canvas).not.toBe(first);
    last().options.onslow(reason, true);
    expect(await findByText(reason)).toBeInTheDocument();
    expect(root.dataset.view).toBe('plain');
    expect(stages).toHaveLength(2);
  });
});

describe('while the 3D view is on its way', () => {
  // A scene that comes when the test says so.
  function held() {
    let arrive = () => undefined as void;
    sceneSeam.load = async () => { await new Promise<void>((done) => { arrive = done; }); return load(); };
    return () => arrive();
  }
  const start = () => {
    const view = render(Home, { pages: allMoons, facts: moonFacts(null), covered: false, ...hooks() });
    return { ...view, root: view.container.querySelector<HTMLElement>('.moon-home')! };
  };
  const listed = (root: HTMLElement) => root.dataset.list !== undefined;

  it('shows the plain list after a moment, says so, and lets go of it when the stage is ready', async () => {
    const arrive = held();
    const { root, findByText, queryByText } = start();
    await waitFor(() => expect(root.dataset.view).toBe('loading'));
    expect(listed(root)).toBe(false);
    expect(await findByText('The 3D view is loading.')).toHaveAttribute('role', 'status');
    expect(root.dataset.view).toBe('loading');
    expect(listed(root)).toBe(true);
    arrive();
    await waitFor(() => expect(root.dataset.view).toBe('orbit'));
    expect(listed(root)).toBe(false);
    expect(queryByText('The 3D view is loading.')).toBeNull();
  });

  it('does not flash the list when the stage is ready at once', async () => {
    const { root } = start();
    await waitFor(() => expect(root.dataset.view).toBe('loading'));
    const seen: boolean[] = [];
    const watch = new MutationObserver(() => { seen.push(listed(root)); });
    watch.observe(root, { attributes: true });
    await waitFor(() => expect(root.dataset.view).toBe('orbit'));
    await new Promise((done) => setTimeout(done, 500));
    watch.disconnect();
    expect(seen).not.toContain(true);
  });

  it('keeps the list that is there when the plain view is switched off', async () => {
    saveOptions({ plain: true });
    const { root } = start();
    await new Promise((done) => setTimeout(done, 20));
    expect(listed(root)).toBe(true);
    const arrive = held();
    saveOptions({ plain: false });
    await waitFor(() => expect(root.dataset.view).toBe('loading'));
    expect(listed(root)).toBe(true);
    await waitFor(() => { arrive(); expect(root.dataset.view).toBe('orbit'); });
    expect(listed(root)).toBe(false);
  });

  it('does not take the moon with the focus away when the stage is made again', async () => {
    const { root } = await mount();
    const logs = root.querySelector<HTMLElement>('[data-moon="logs"]')!;
    logs.focus();
    const arrive = held();
    last().options.onslow('The graphics card stopped the 3D view.', true);
    await waitFor(() => expect(root.dataset.view).toBe('loading'));
    expect(listed(root)).toBe(true);
    expect(logs).toHaveFocus();
    await waitFor(() => { arrive(); expect(root.dataset.view).toBe('orbit'); });
    expect(last().stage.focus).toHaveBeenCalledWith('logs');
  });

  it('scrolls to the moon that an arrow key gives the focus, but not in the 3D view', async () => {
    const arrive = held();
    const { root } = start();
    await waitFor(() => expect(listed(root)).toBe(true));
    const focus = vi.spyOn(HTMLElement.prototype, 'focus');
    await fireEvent.keyDown(document.body, { key: 'ArrowDown' });
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: false });
    arrive();
    await waitFor(() => expect(root.dataset.view).toBe('orbit'));
    await fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' });
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
  });
});

describe('what the home leaves alone', () => {
  const plainly = async (prepare: () => void) => {
    prepare();
    const { container } = render(Home, { pages: allMoons, facts: moonFacts(null), covered: false, ...hooks() });
    await new Promise((done) => setTimeout(done, 20));
    expect(container.querySelector<HTMLElement>('.moon-home')!.dataset.view).toBe('plain');
    expect(load).not.toHaveBeenCalled();
  };
  it('does not ask for three.js in the plain view', () => plainly(() => saveOptions({ plain: true })));
  it('does not ask for three.js with ?nowebgl', () => plainly(() => history.replaceState(null, '', '/?nowebgl')));
  it('does not ask for three.js without WebGL 2', () => plainly(() => { vi.mocked(HTMLCanvasElement.prototype.getContext).mockReturnValue(null); }));

  it('shows its stage to a browser test only with ?force', async () => {
    const { unmount } = await mount();
    expect('nightagentMoon' in window).toBe(false);
    unmount();
    history.replaceState(null, '', '/?force');
    const second = await mount();
    expect((window as unknown as { nightagentMoon: { stage: unknown } }).nightagentMoon.stage).toBe(last().stage);
    second.unmount();
    expect((window as unknown as { nightagentMoon: { stage: unknown } }).nightagentMoon.stage).toBeNull();
  });

  it('says that the service is offline, in words', async () => {
    const facts: MoonFacts = { ...moonFacts(null), online: false };
    const { findByText } = await mount({ facts });
    expect(await findByText('Service offline.')).toHaveAttribute('role', 'status');
  });

  it('focuses the gear when no moon is named', async () => {
    const { component, getByRole } = await mount();
    component.focusMoon(null);
    expect(getByRole('button', { name: 'Settings' })).toHaveFocus();
  });
});
