import { afterEach, describe, expect, it, vi } from 'vitest';
import { guardLeave } from './leave-guard';

const removals: (() => void)[] = [];
afterEach(() => { removals.splice(0).forEach((remove) => remove()); history.replaceState(null, '', '#'); });

function go(from: string, to: string) {
  history.replaceState(null, '', to);
  window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL: `http://localhost/${from}`, newURL: `http://localhost/${to}` }));
}

describe('guardLeave', () => {
  // Chromium calls the listeners of window in the order they were added, also capturing ones, so one that is added
  // with a page would come after the router, which removes the page. jsdom has another order and cannot show it.
  it('listens from the start, before the router does, and not only once a page asks for it', async () => {
    vi.resetModules();
    const added = vi.spyOn(window, 'addEventListener');
    const fresh = await import('./leave-guard');
    expect(added.mock.calls.map(([type]) => type)).toEqual(['hashchange']);
    fresh.guardLeave({ blocks: () => false, ask: () => undefined })();
    expect(added).toHaveBeenCalledOnce();
    window.removeEventListener('hashchange', added.mock.calls[0][1] as EventListener, { capture: true });
    added.mockRestore();
  });

  it('asks what lies on top first, and then what is below it', () => {
    let top = true;
    const askPage = vi.fn(), askSheet = vi.fn(), router = vi.fn();
    removals.push(guardLeave({ blocks: () => true, ask: askPage }), guardLeave({ blocks: () => top, ask: askSheet }));
    window.addEventListener('hashchange', router);
    removals.push(() => window.removeEventListener('hashchange', router));
    go('#settings', '#runs');
    expect(askSheet).toHaveBeenCalledWith('#runs');
    expect(askPage).not.toHaveBeenCalled();
    expect(location.hash).toBe('#settings');
    top = false;
    go('#settings', '#runs');
    expect(askPage).toHaveBeenCalledWith('#runs');
    expect(router).not.toHaveBeenCalled();
  });

  it('lets an address through that loses nothing, and everything once it is removed', () => {
    const ask = vi.fn(), router = vi.fn();
    const remove = guardLeave({ blocks: (hash) => hash !== '#settings/sources', ask });
    window.addEventListener('hashchange', router);
    removals.push(() => window.removeEventListener('hashchange', router));
    go('#settings', '#settings/sources');
    remove();
    go('#settings/sources', '#runs');
    expect(ask).not.toHaveBeenCalled();
    expect(router).toHaveBeenCalledTimes(2);
  });
});
