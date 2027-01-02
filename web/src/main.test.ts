// The branch of main.ts: which interface is mounted, and with which address. main.ts itself mounts on import.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { interfaceKey, mountedInterface, startInterface } from './lib/interface';

function start(address: string, loadMoon?: () => Promise<() => void>) {
  history.replaceState({ kept: 1 }, '', address);
  const seen: string[] = [];
  const show = (name: string) => () => { seen.push(`${name} ${mountedInterface()} ${location.pathname}${location.search}${location.hash}`); };
  const load = vi.fn(loadMoon ?? (async () => show('moon')));
  return { seen, load, done: startInterface(show('classic'), load) };
}

afterEach(() => { localStorage.clear(); history.replaceState(null, '', '/'); vi.restoreAllMocks(); });

describe('startInterface', () => {
  it('mounts classic at once and loads nothing of Moon mode', () => {
    const { seen, load } = start('/#prompts');
    expect(seen).toEqual(['classic classic /#prompts']);
    expect(load).not.toHaveBeenCalled();
  });

  it('shows Runs for #reports in classic, which has no such page, and keeps the rest of the address', () => {
    expect(start('/?page=history&tab=reports#reports').seen).toEqual(['classic classic /?page=history&tab=reports#runs']);
    expect(history.state).toEqual({ kept: 1 });
    expect(start('/#/reports').seen).toEqual(['classic classic /#runs']);
    expect(start('/#reportsx').seen).toEqual(['classic classic /#reportsx']);
  });

  it('mounts Moon mode when it is chosen, and leaves its #reports alone', async () => {
    localStorage.setItem(interfaceKey, 'moon');
    const { seen, done } = start('/#reports');
    await done;
    expect(seen).toEqual(['moon moon /#reports']);
  });

  it('falls back to classic when Moon mode cannot load, also on #reports', async () => {
    const said = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { seen, done } = start('/?ui=moon#reports', async () => { throw new Error('no chunk'); });
    await done;
    expect(seen).toEqual(['classic classic /?ui=moon#runs']);
    expect(said).toHaveBeenCalledOnce();
  });
});
