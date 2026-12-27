import { get } from 'svelte/store';
import type { ComponentType } from 'svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { parseHash, type RouteID } from './index';
import { createPageView, type PageLoader } from './page-view';

type Answer = { resolve: (page: ComponentType) => void; reject: (reason: Error) => void };

// Every loader waits until the test answers it, so the test decides which page arrives first.
function setup(saveData = false) {
  const asked: RouteID[] = [];
  const answers = new Map<RouteID, Answer>();
  const page = (id: string) => ({ page: id }) as unknown as ComponentType;
  const loader = (id: RouteID): PageLoader => () => {
    asked.push(id);
    return new Promise((resolve, reject) => {
      answers.set(id, { resolve: (component) => resolve({ default: component }), reject });
    });
  };
  const ids = ['prompts', 'runs', 'settings', 'logs'] as RouteID[];
  const loaders = Object.fromEntries(ids.map((id) => [id, loader(id)])) as Record<RouteID, PageLoader>;
  const idle: Array<() => void> = [];
  const browser = {
    navigator: { connection: { saveData } },
    requestIdleCallback: (run: () => void) => idle.push(run),
    setTimeout: (run: () => void, ms: number) => window.setTimeout(run, ms),
    clearTimeout: (timer: number) => window.clearTimeout(timer)
  } as unknown as Window;
  const view = createPageView(loaders, parseHash('#prompts'), browser);
  const arrive = async (id: RouteID) => { answers.get(id)?.resolve(page(id)); await Promise.resolve(); };
  return { view, asked, answers, idle, page, arrive, shown: () => get(view) };
}

afterEach(() => { vi.useRealTimers(); });

describe('createPageView', () => {
  it('shows the shell of the first address with nothing in it until its page is there', async () => {
    const { view, shown, arrive, page } = setup();
    const first = view.show(parseHash('#prompts'));
    expect(shown()).toMatchObject({ route: { id: 'prompts' }, page: null, failed: false, slow: '' });
    await arrive('prompts');
    await first;
    expect(shown()).toMatchObject({ route: { id: 'prompts' }, page: page('prompts'), failed: false });
  });

  it('keeps the page before, with its route, until the next one is ready', async () => {
    const { view, shown, arrive, page } = setup();
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    const next = view.show(parseHash('#settings/models'));
    expect(shown()).toMatchObject({ route: { id: 'prompts' }, page: page('prompts') });
    await arrive('settings');
    await next;
    expect(shown()).toMatchObject({ route: { hash: '#settings/models' }, page: page('settings') });
  });

  it('shows a page that it has already at once', async () => {
    const { view, shown, arrive, asked } = setup();
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    void view.show(parseHash('#prompts/waiting'));
    expect(shown().route.hash).toBe('#prompts/waiting');
    expect(asked).toEqual(['prompts']);
  });

  it('drops a page that arrives after the person went elsewhere', async () => {
    const { view, shown, arrive, page } = setup();
    const settings = view.show(parseHash('#settings'));
    const runs = view.show(parseHash('#runs'));
    await arrive('runs');
    await runs;
    await arrive('settings');
    await settings;
    expect(shown()).toMatchObject({ route: { id: 'runs' }, page: page('runs') });
  });

  it('says that a page is on its way only after a second, and stops when it is there', async () => {
    vi.useFakeTimers();
    const { view, shown, arrive } = setup();
    const settings = view.show(parseHash('#settings'));
    vi.advanceTimersByTime(900);
    expect(shown().slow).toBe('');
    vi.advanceTimersByTime(200);
    expect(shown().slow).toBe('Settings');
    await arrive('settings');
    await settings;
    expect(shown().slow).toBe('');
  });

  it('does not name a page as on its way after the person went elsewhere', async () => {
    vi.useFakeTimers();
    const { view, shown, arrive } = setup();
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    void view.show(parseHash('#settings'));
    void view.show(parseHash('#prompts'));
    vi.advanceTimersByTime(1_500);
    expect(shown()).toMatchObject({ route: { id: 'prompts' }, slow: '' });
  });

  it('says that a page could not load, and asks for it again on the next visit', async () => {
    const { view, shown, answers, arrive, asked, page } = setup();
    const settings = view.show(parseHash('#settings'));
    answers.get('settings')?.reject(new Error('Failed to fetch dynamically imported module'));
    await settings;
    expect(shown()).toMatchObject({ route: { id: 'settings' }, page: null, failed: true, slow: '' });
    const again = view.show(parseHash('#settings'));
    await arrive('settings');
    await again;
    expect(asked).toEqual(['settings', 'settings']);
    expect(shown()).toMatchObject({ page: page('settings'), failed: false });
  });

  it('fetches the other pages one by one once the first is shown and the browser is idle', async () => {
    const { view, arrive, asked, idle } = setup();
    const first = view.show(parseHash('#prompts'));
    expect(idle).toHaveLength(0);
    await arrive('prompts');
    await first;
    expect(asked).toEqual(['prompts']);
    expect(idle).toHaveLength(1);
    idle[0]();
    await Promise.resolve();
    expect(asked).toEqual(['prompts', 'runs']);
    await arrive('runs');
    await Promise.resolve();
    expect(asked).toEqual(['prompts', 'runs', 'settings']);
  });

  it('fetches nothing more ahead once the app is gone', async () => {
    const { view, arrive, asked, idle } = setup();
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    idle[0]();
    await Promise.resolve();
    expect(asked).toEqual(['prompts', 'runs']);
    view.stop();
    await arrive('runs');
    await Promise.resolve();
    expect(asked).toEqual(['prompts', 'runs']);
  });

  it('fetches nothing ahead when the app is gone before the browser is idle', async () => {
    const { view, arrive, asked, idle } = setup();
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    view.stop();
    idle[0]();
    await Promise.resolve();
    expect(asked).toEqual(['prompts']);
  });

  it('fetches nothing ahead when the browser asks to save data', async () => {
    const { view, arrive, asked, idle } = setup(true);
    const first = view.show(parseHash('#prompts'));
    await arrive('prompts');
    await first;
    expect(idle).toHaveLength(0);
    expect(asked).toEqual(['prompts']);
  });
});
