import { tick, type ComponentType } from 'svelte';
import { writable, type Readable } from 'svelte/store';
import type { Route, RouteID } from './index';

export type PageLoader = () => Promise<{ default: ComponentType }>;

// What the shell shows: route with its page, or with nothing while the first page is on its way, or failed when
// the page could not load. slow is the title of a page that has been on its way for a while.
export type PageView = { route: Route; page: ComponentType | null; failed: boolean; slow: string };

export type PageViewStore = Readable<PageView> & { show(route: Route): Promise<void>; stop(): void };

type Browser = Window & { navigator: Navigator & { connection?: { saveData?: boolean } } };

const slowAfter = 1_000;

// Pages are fetched when they are first asked for. The page before stays, with its title and its place in the
// navigation, until the next one is ready, so nothing flashes in between.
export function createPageView(loaders: Record<RouteID, PageLoader>, first: Route, browser: Browser = window): PageViewStore {
  const loaded = new Map<RouteID, ComponentType>();
  const state = writable<PageView>({ route: first, page: null, failed: false, slow: '' });
  let latest = 0;
  let ahead = false;
  let stopped = false;

  async function load(id: RouteID): Promise<ComponentType> {
    const page = loaded.get(id) ?? (await loaders[id]()).default;
    loaded.set(id, page);
    return page;
  }

  // Later clicks are instant. A page that cannot be fetched ahead ends this: it is asked for again when it is opened,
  // and says then that it could not load.
  async function loadOthers() {
    try {
      for (const id of Object.keys(loaders) as RouteID[]) {
        if (stopped) return;
        await load(id);
      }
    } catch {
      return;
    }
  }

  function loadAhead() {
    if (ahead || browser.navigator.connection?.saveData) return;
    ahead = true;
    const run = () => { void loadOthers(); };
    // Safari has no requestIdleCallback.
    if (browser.requestIdleCallback) browser.requestIdleCallback(run);
    else browser.setTimeout(run, 1);
  }

  // show ends when route is on the page, or when the person has gone elsewhere since.
  async function show(route: Route) {
    const request = ++latest;
    let page = loaded.get(route.id) ?? null;
    if (!page) {
      const timer = browser.setTimeout(() => {
        if (request === latest) state.update((view) => ({ ...view, slow: route.title }));
      }, slowAfter);
      page = await load(route.id).catch(() => null);
      browser.clearTimeout(timer);
      if (request !== latest) return;
    }
    state.set({ route, page, failed: !page, slow: '' });
    if (page) loadAhead();
    await tick();
  }

  // stop ends the fetching ahead: the app is gone.
  function stop() {
    stopped = true;
  }

  return { subscribe: state.subscribe, show, stop };
}
