import { fireEvent, render } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { allMoons } from './registry';
import type { MoonFacts, MoonPage, MoonPageID } from './contracts';
import { moonOptions, saveOptions } from './options';
import Home from './Home.svelte';

const facts: MoonFacts = { running: 1, ahead: 2, atRisk: false, online: true, pages: { runs: { hint: '1 running, 2 ahead', mark: 'live' }, history: { hint: 'Last run finished', mark: null }, schedules: { hint: 'Next at 22:00', mark: 'needs' } } };

function mount(pages: MoonPage[] = allMoons, extra: Record<string, unknown> = {}) {
  const hooks = { onopen: vi.fn(), onwarm: vi.fn(), ongear: vi.fn(), onlogo: vi.fn(), onsheep: vi.fn() };
  const view = render(Home, { pages, facts, covered: false, ...hooks, ...extra });
  const word = (id: MoonPageID) => view.container.querySelector<HTMLButtonElement>(`[data-moon="${id}"]`) as HTMLButtonElement;
  return { ...view, hooks, word, root: view.container.querySelector('.moon-home') as HTMLElement };
}

afterEach(() => { history.replaceState(null, '', '/'); saveOptions({ look: 2 }); });

describe('the plain view', () => {
  it('draws a button for each of the four moons, with label and hint as its name', () => {
    const { container, word } = mount();
    expect(container.querySelectorAll('[data-moon]')).toHaveLength(4);
    expect(word('runs').textContent).toMatch(/Runs/);
    expect(word('runs').textContent).toMatch(/1 running, 2 ahead/);
    expect(word('runs').textContent).toMatch(/running now/); // the mark as text
    expect(word('schedules').textContent).toMatch(/needs you/);
    expect(word('logs').textContent).not.toMatch(/\(/); // no hint, no mark
  });
  it('names the tabs of a grouped moon before its news, and always has the hint the scene measures', () => {
    const { container, word } = mount(allMoons, { facts: { ...facts, pages: { runs: facts.pages.runs } } });
    const hint = (id: MoonPageID) => word(id).querySelector('.word-hint')?.textContent?.trim();
    expect(hint('runs')).toBe('Queue · Drafts 1 running, 2 ahead');
    expect(hint('history')).toBe('Runs · Reports'); // no news
    expect(hint('logs')).toBe(''); // no tabs, no news
    expect(container.querySelectorAll('.word-hint')).toHaveLength(4);
    expect(container.querySelectorAll('.word-views')).toHaveLength(2);
  });
  it('tells a screen reader the tabs with the button', () => {
    const { getByRole } = mount();
    expect(getByRole('button', { name: /^Runs.*Queue · Drafts 1 running, 2 ahead$/ })).toBeTruthy();
  });
  it('has the root in the plain view, the icons as SVG and no canvas in the plain view', async () => {
    history.replaceState(null, '', '/?nowebgl');
    const { root, word, findByText } = mount();
    expect(root.dataset.view).toBe('plain');
    expect(word('history').querySelector('svg.cut')).not.toBeNull();
    expect(root.querySelector('canvas')).toBeNull();
    expect(await findByText(/no 3D graphics/)).toBeTruthy();
  });
  it('says why the 3D home is not there when the scene is not in this build', async () => {
    const { findByText, root } = mount();
    await findByText(/not available in this build|no 3D graphics|plain view/);
    expect(root.dataset.view).toBe('plain');
  });
});

describe('events', () => {
  it('opens on a click, warms on hover and focus, and calls the gear and the logo', async () => {
    const { word, hooks, getByRole } = mount();
    await fireEvent.click(word('schedules'));
    expect(hooks.onopen).toHaveBeenCalledWith('schedules');
    await fireEvent.mouseEnter(word('logs'));
    word('history').focus();
    expect(hooks.onwarm).toHaveBeenCalledWith('history');
    await fireEvent.click(getByRole('button', { name: 'Settings' }));
    expect(hooks.ongear).toHaveBeenCalledTimes(1);
    await fireEvent.click(getByRole('button', { name: 'NightAgent' }), { detail: 0 });
    expect(hooks.onlogo).toHaveBeenCalledTimes(1);
    expect(hooks.onsheep).not.toHaveBeenCalled();
    expect(hooks.onopen).toHaveBeenCalledTimes(1);
  });
  it('goes home after a plain click and opens the sheep on a double-click, not both', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      const { hooks, getByRole } = mount();
      const logo = getByRole('button', { name: 'NightAgent' });
      await fireEvent.click(logo, { detail: 1 });
      expect(hooks.onlogo).not.toHaveBeenCalled();
      vi.advanceTimersByTime(300);
      expect(hooks.onlogo).toHaveBeenCalledTimes(1);
      await fireEvent.click(logo, { detail: 1 });
      await fireEvent.click(logo, { detail: 2 });
      vi.advanceTimersByTime(1000);
      expect(hooks.onsheep).toHaveBeenCalledTimes(1);
      expect(hooks.onlogo).toHaveBeenCalledTimes(1);
      expect(hooks.onopen).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });
  it('opens the sheep on a long press', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      const { hooks, getByRole } = mount();
      getByRole('button', { name: 'NightAgent' }).dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, isPrimary: true, pointerId: 1, pointerType: 'mouse', button: 0 }));
      vi.advanceTimersByTime(600);
      expect(hooks.onsheep).toHaveBeenCalledTimes(1);
      expect(hooks.onlogo).not.toHaveBeenCalled();
      window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1 }));
    } finally {
      vi.useRealTimers();
    }
  });
  it('marks the logo as the current page while the home is shown', () => {
    const { getByRole } = mount();
    expect(getByRole('button', { name: 'NightAgent' })).toHaveAttribute('aria-current', 'page');
  });
  it('keeps the heading and puts the logo button inside it', () => {
    const { getByRole } = mount();
    expect(getByRole('heading', { level: 1 })).toContainElement(getByRole('button', { name: 'NightAgent' }));
  });
  it('shows the name as a heading when there is no logo action', () => {
    const { queryByRole } = mount(allMoons, { onlogo: null });
    expect(queryByRole('button', { name: 'NightAgent' })).toBeNull();
  });
  it('makes the home inert while a page covers it, and leaves the h1 to the page', async () => {
    const { root, rerender } = mount(allMoons, { onlogo: null });
    expect(root.hasAttribute('inert')).toBe(false);
    expect(root.querySelectorAll('h1')).toHaveLength(1);
    await rerender({ covered: true });
    expect(root.querySelector('h1')).toBeNull();
    expect(root.hasAttribute('inert')).toBe(true);
  });
  it('focusMoon focuses the button, and stoneOf gives a colour', () => {
    const { component, word } = mount();
    component.focusMoon('logs');
    expect(document.activeElement).toBe(word('logs'));
    expect(component.stoneOf('runs')).toMatch(/^#[0-9a-f]{6}$/i);
    expect(() => { component.depart('runs'); component.arrive(); component.release(); }).not.toThrow();
  });
});

describe('keys', () => {
  const press = (key: string, target: Element | Window = document.body) => fireEvent.keyDown(target, { key });
  it('moves along the orbit order with arrows, wraps, and goes Home and End', async () => {
    const { word } = mount();
    word('runs').focus();
    await press('ArrowRight', word('runs'));
    expect(document.activeElement).toBe(word('history'));
    await press('ArrowLeft', word('history'));
    await press('ArrowLeft', word('runs'));
    expect(document.activeElement).toBe(word('logs'));
    await press('Home', word('logs'));
    expect(document.activeElement).toBe(word('runs'));
    await press('End', word('runs'));
    expect(document.activeElement).toBe(word('logs'));
    await press('ArrowDown', word('logs'));
    expect(document.activeElement).toBe(word('runs'));
  });
  it('scrolls the plain view to the moon that gets the focus, which may be out of sight', async () => {
    const { component, word } = mount();
    const focus = vi.spyOn(HTMLElement.prototype, 'focus');
    await press('ArrowDown');
    expect(document.activeElement).toBe(word('runs'));
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: false });
    component.focusMoon('logs');
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: false });
    focus.mockRestore();
  });
  it('lets Enter and Space be the button: a keyboard click opens the moon', async () => {
    const { word, hooks } = mount();
    word('logs').focus();
    await fireEvent.click(word('logs'), { detail: 0 });
    expect(hooks.onopen).toHaveBeenCalledWith('logs');
  });
  it('chooses the look with 1, 2 and 3, but not while typing or covered', async () => {
    const { rerender } = mount();
    await press('1');
    expect(get(moonOptions).look).toBe(1);
    await press('3');
    expect(get(moonOptions).look).toBe(3);
    const field = document.body.appendChild(document.createElement('input'));
    await press('2', field);
    expect(get(moonOptions).look).toBe(3);
    field.remove();
    await rerender({ covered: true });
    await press('2');
    expect(get(moonOptions).look).toBe(3);
  });
});
