import { fireEvent, render, screen } from '@testing-library/svelte';
import { describe, expect, it, vi } from 'vitest';
import InterfaceSwitch from './InterfaceSwitch.svelte';

// A window that remembers what was stored and where it was sent.
function fakeWindow(search = '') {
  const store = new Map<string, string>();
  const assign = vi.fn();
  const browser = {
    localStorage: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => void store.set(key, value) },
    location: { pathname: '/', search, hash: '#runs', assign }
  } as unknown as Window;
  return { browser, store, assign };
}

describe('InterfaceSwitch', () => {
  it('names the choice, explains it and marks the current interface', () => {
    const { browser } = fakeWindow();
    render(InterfaceSwitch, { current: 'classic', browser });
    expect(screen.getByRole('group', { name: 'Interface' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Classic' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: 'Moon' }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByText('Moon mode shows the pages as moons around the moon. The choice is remembered in this browser only.')).toBeTruthy();
  });

  it('remembers Moon and loads its address', async () => {
    const { browser, store, assign } = fakeWindow();
    render(InterfaceSwitch, { current: 'classic', browser });
    await fireEvent.click(screen.getByRole('button', { name: 'Moon' }));
    expect(store.get('nightagent.interface')).toBe('moon');
    expect(assign).toHaveBeenCalledWith('/?ui=moon#runs');
  });

  it('remembers Classic and leaves Moon\'s address parts behind', async () => {
    const { browser, store, assign } = fakeWindow('?ui=moon&page=runs');
    render(InterfaceSwitch, { current: 'moon', browser });
    await fireEvent.click(screen.getByRole('button', { name: 'Classic' }));
    expect(store.get('nightagent.interface')).toBe('classic');
    expect(assign).toHaveBeenCalledWith('/#runs');
  });

  it('does nothing when the current interface is chosen again', async () => {
    const { browser, store, assign } = fakeWindow();
    render(InterfaceSwitch, { current: 'classic', browser });
    await fireEvent.click(screen.getByRole('button', { name: 'Classic' }));
    expect(store.size).toBe(0);
    expect(assign).not.toHaveBeenCalled();
  });
});
