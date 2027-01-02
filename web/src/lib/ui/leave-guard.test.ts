import { afterEach, describe, expect, it, vi } from 'vitest';
import { guardLeave, stepTaken } from './leave-guard';
import { goBack, goForward, visit } from './test-history';

const removals: (() => void)[] = [];
afterEach(() => { removals.splice(0).forEach((remove) => remove()); });
const hash = () => window.location.hash;

// guard asks about everything while unsaved is true. The question is answered with keep or discard.
function guard() {
  const state = { unsaved: true, asked: 0, go: () => undefined as void };
  removals.push(guardLeave({ blocks: () => state.unsaved, ask: (go) => { state.asked += 1; state.go = go; } }));
  return {
    state,
    asked: (times: number) => vi.waitFor(() => expect(state.asked).toBe(times)),
    discard: () => { state.unsaved = false; state.go(); }
  };
}

describe('guardLeave', () => {
  // Chromium calls the listeners of window in the order they were added, also capturing ones, so one that is added
  // with a page would come after the router, which removes the page. jsdom has another order and cannot show it.
  it('listens from the start, before the router does, and not only once a page asks for it', async () => {
    vi.resetModules();
    const added = vi.spyOn(window, 'addEventListener');
    const fresh = await import('./leave-guard');
    expect(added.mock.calls.map(([type]) => type)).toEqual(['hashchange', 'popstate']);
    fresh.guardLeave({ blocks: () => false, ask: () => undefined })();
    expect(added).toHaveBeenCalledTimes(2);
    for (const [type, listener] of added.mock.calls) window.removeEventListener(type, listener as EventListener, { capture: type === 'hashchange' });
    added.mockRestore();
  });

  it('leaves the history as it was after Back and Keep', async () => {
    await visit('#one', '#two', '#three', '#four');
    await goBack();
    const { asked, state } = guard();
    const length = window.history.length;
    await goBack();
    await asked(1);
    expect(hash()).toBe('#three');
    expect(window.history.length).toBe(length);
    state.unsaved = false;
    await goForward();
    expect(hash()).toBe('#four');
    await goBack();
    await goBack();
    expect(hash()).toBe('#two');
  });

  it('goes on after Back and Discard as if nobody had asked', async () => {
    await visit('#one', '#two', '#three');
    const { asked, discard } = guard();
    const length = window.history.length;
    await goBack();
    await asked(1);
    discard();
    await vi.waitFor(() => expect(hash()).toBe('#two'));
    expect(window.history.length).toBe(length);
    await goBack();
    expect(hash()).toBe('#one');
    await goForward();
    await goForward();
    expect(hash()).toBe('#three');
  });

  it('does the same for Forward', async () => {
    await visit('#one', '#two', '#three');
    await goBack();
    await goBack();
    const { asked, discard } = guard();
    await goForward();
    await asked(1);
    expect(hash()).toBe('#one');
    discard();
    await vi.waitFor(() => expect(hash()).toBe('#two'));
    await goForward();
    expect(hash()).toBe('#three');
  });

  it('asks once when Back is pressed twice, and then goes both steps', async () => {
    await visit('#one', '#two', '#three');
    const { asked, discard } = guard();
    // The second one comes before the first is undone.
    window.addEventListener('popstate', () => window.history.back(), { once: true });
    window.history.back();
    await asked(1);
    expect(hash()).toBe('#three');
    discard();
    await vi.waitFor(() => expect(hash()).toBe('#one'));
  });

  it('goes to a new address after Discard, and Back then returns to the page', async () => {
    await visit('#one', '#two');
    const { asked, discard } = guard();
    window.location.hash = '#new';
    await asked(1);
    expect(hash()).toBe('#two');
    discard();
    await vi.waitFor(() => expect(hash()).toBe('#new'));
    await goBack();
    expect(hash()).toBe('#two');
  });

  it('asks what lies on top first, and then what is below it', async () => {
    await visit('#one', '#two');
    const page = guard(), sheet = guard(), router = vi.fn();
    window.addEventListener('hashchange', router);
    removals.push(() => window.removeEventListener('hashchange', router));
    await goBack();
    await sheet.asked(1);
    expect(page.state.asked).toBe(0);
    sheet.discard();
    await page.asked(1);
    expect(hash()).toBe('#two');
    expect(router).not.toHaveBeenCalled();
    page.discard();
    await vi.waitFor(() => expect(hash()).toBe('#one'));
    expect(router).toHaveBeenCalledOnce();
  });

  // A page compares the address with the one it goes to itself, which is '' while it goes nowhere (PromptsPage).
  it('asks before an empty address too, so that a dirty draft is not lost on the way out', async () => {
    await visit('#one', '#prompts/waiting');
    const ask = vi.fn();
    removals.push(guardLeave({ blocks: (target) => target !== '', ask }));
    window.location.hash = '';
    await vi.waitFor(() => expect(ask).toHaveBeenCalledOnce());
    expect(hash()).toBe('#prompts/waiting');
  });

  // Chromium sends no hashchange there, and jsdom does, so here it comes a second time.
  it('asks once about a step that Moon mode tells of, also when the browser tells of it too', async () => {
    await visit('#one', '#two');
    window.history.replaceState(window.history.state, '', '?page=two#two');
    const { asked, state } = guard();
    let query = window.location.search;
    const step = () => { if (query !== window.location.search) { query = window.location.search; stepTaken(); } };
    window.addEventListener('popstate', step);
    removals.push(() => window.removeEventListener('popstate', step));
    window.history.back();
    await asked(1);
    await new Promise((done) => setTimeout(done, 50));
    expect(state.asked).toBe(1);
    expect(window.location.search + hash()).toBe('?page=two#two');
  });

  // Chromium's order after Back from the moon: Moon mode tells of the step and no event of the browser follows. The
  // page then changes its address without a word, and a link leads to the address of the step again.
  it('hears of a link back to the address of a step that only Moon mode told of', async () => {
    await visit('#settings/harness');
    stepTaken();
    window.history.replaceState(window.history.state, '', '#settings/projects');
    const router = vi.fn();
    window.addEventListener('hashchange', router);
    removals.push(() => window.removeEventListener('hashchange', router));
    await visit('#settings/harness');
    expect(router).toHaveBeenCalledOnce();
    expect(window.history.state.nightagentEntry).toEqual(expect.any(Number));
  });

  it('lets an address through that loses nothing, and everything once it is removed', async () => {
    await visit('#settings');
    const ask = vi.fn();
    const remove = guardLeave({ blocks: (target) => target !== '#settings/sources', ask });
    await visit('#settings/sources');
    remove();
    await visit('#runs');
    expect(ask).not.toHaveBeenCalled();
    expect(hash()).toBe('#runs');
  });
});
