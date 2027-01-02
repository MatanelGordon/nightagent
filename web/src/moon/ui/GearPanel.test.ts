import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { moonOptions, saveOptions } from '../options';
import GearPanel from './GearPanel.svelte';

const open = (onclose = vi.fn()) => ({ onclose, ...render(GearPanel, { open: true, onclose }) });
const group = (name: string) => screen.getByRole('group', { name });
const inGroup = (name: string, button: string) => fireEvent.click(Array.from(group(name).querySelectorAll('button')).find((item) => item.textContent === button)!);

beforeEach(() => { localStorage.clear(); saveOptions({ look: 2, still: null, nudge: true, plain: false, depth: 'simple', carve: 'normal', light: 'normal', speed: 'normal', colour: {} }); });
afterEach(() => { document.body.innerHTML = ''; });

describe('GearPanel', () => {
  it('renders nothing while closed', () => {
    render(GearPanel, { open: false, onclose: vi.fn() });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows Simple first and Advanced after the toggle', async () => {
    open();
    expect(screen.getByRole('dialog', { name: 'Settings' }).getAttribute('aria-modal')).toBe('true');
    expect(group('Interface')).toBeTruthy();
    expect(group('Look')).toBeTruthy();
    expect(group('Reduce motion')).toBeTruthy();
    expect(screen.getByRole('switch', { name: 'Plain view' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Carving' })).toBeNull();
    await inGroup('How much to show', 'Advanced');
    expect(get(moonOptions).depth).toBe('advanced');
    for (const name of ['Carving', 'Light', 'Speed of the transmission', 'Colour of the little moons']) expect(group(name)).toBeTruthy();
    expect(screen.getByRole('switch', { name: 'The pointer turns the orbit' })).toBeTruthy();
    await inGroup('How much to show', 'Simple');
    expect(screen.queryByRole('group', { name: 'Carving' })).toBeNull();
  });

  it('names the three looks and saves the one chosen', async () => {
    open();
    expect(Array.from(group('Look').querySelectorAll('button')).map((item) => item.textContent)).toEqual(['Realistic', 'Blue night', 'Low poly']);
    await inGroup('Look', 'Low poly');
    expect(get(moonOptions).look).toBe(3);
  });

  it('saves reduce motion as system, on and off', async () => {
    open();
    await inGroup('Reduce motion', 'On');
    expect(get(moonOptions).still).toBe(true);
    await inGroup('Reduce motion', 'Off');
    expect(get(moonOptions).still).toBe(false);
    await inGroup('Reduce motion', 'System');
    expect(get(moonOptions).still).toBeNull();
  });

  it('saves the plain view at once', async () => {
    open();
    await fireEvent.click(screen.getByRole('switch', { name: 'Plain view' }));
    expect(get(moonOptions).plain).toBe(true);
  });

  it('saves each Advanced control with the right patch', async () => {
    open();
    await inGroup('How much to show', 'Advanced');
    await inGroup('Colour of the little moons', 'Off');
    expect(get(moonOptions).colour).toEqual({ 2: 'off' });
    await inGroup('Look', 'Realistic');
    await inGroup('Colour of the little moons', 'Full');
    expect(get(moonOptions).colour).toEqual({ 1: 'full', 2: 'off' });
    await inGroup('Carving', 'Deep');
    await inGroup('Light', 'Front');
    await inGroup('Speed of the transmission', 'Fast');
    await fireEvent.click(screen.getByRole('switch', { name: 'The pointer turns the orbit' }));
    expect(get(moonOptions)).toMatchObject({ carve: 'deep', light: 'front', speed: 'fast', nudge: false });
  });

  it('links to the real Settings page and closes', async () => {
    const { onclose } = open();
    const link = screen.getByRole('link', { name: 'All settings' });
    expect(link.getAttribute('href')).toBe('#settings');
    await fireEvent.click(link);
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it('closes with the button and with Escape, and has the credits', async () => {
    const { onclose } = open();
    await fireEvent.click(screen.getByRole('button', { name: 'Close settings' }));
    expect(onclose).toHaveBeenCalledTimes(1);
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(onclose).toHaveBeenCalledTimes(2);
    expect(screen.getByText("Moon images: NASA's Scientific Visualization Studio, Ernie Wright (USRA), Noah Petro (NASA/GSFC). 3D by three.js (MIT).")).toBeTruthy();
  });
});
