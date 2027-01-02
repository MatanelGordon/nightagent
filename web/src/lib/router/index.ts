import { words } from '../words';
import { tick } from 'svelte';
import { writable, type Readable } from 'svelte/store';

export type RouteID =
  | 'runs' | 'run' | 'step' | 'report' | 'page' | 'night'
  | 'prompts' | 'schedules' | 'schedule-new' | 'schedule' | 'schedule-edit'
  | 'settings' | 'project' | 'logs' | 'logs-run' | 'logs-step' | 'not-found';

export type Route = {
  id: RouteID;
  title: string;
  // none: a page that belongs to no section, so the navigation marks none.
  section: 'runs' | 'logs' | 'prompts' | 'schedules' | 'settings' | 'none';
  hash: string;
  params: Record<string, string>;
  unknown: boolean;
};

type RouteDefinition = {
  id: RouteID;
  title: string;
  section: Route['section'];
  pattern: RegExp;
  params?: string[];
};

const definitions: RouteDefinition[] = [
  { id: 'runs', title: words.runs, section: 'runs', pattern: /^runs$/ },
  // By prompt, and one prompt's details over that list.
  { id: 'runs', title: words.runs, section: 'runs', pattern: /^runs\/(prompts)$/, params: ['view'] },
  { id: 'runs', title: words.runs, section: 'runs', pattern: /^runs\/(prompts)\/([^/]+)\/([^/]+)$/, params: ['view', 'run', 'step'] },
  { id: 'run', title: words.run, section: 'runs', pattern: /^run\/([^/]+)$/, params: ['run'] },
  // A last segment names the open tab of the step. #run/<run>/<step>/report is the report's own page.
  { id: 'step', title: words.step, section: 'runs', pattern: /^step\/([^/]+)\/([^/]+)(?:\/(rerun))?(?:\/(answer|report|log))?$/, params: ['run', 'step', 'rerun', 'tab'] },
  { id: 'report', title: words.report, section: 'runs', pattern: /^run\/([^/]+)\/([^/]+)\/report$/, params: ['run', 'step'] },
  { id: 'report', title: words.report, section: 'runs', pattern: /^report\/([^/]+)\/([^/]+)$/, params: ['run', 'step'] },
  { id: 'page', title: 'Page', section: 'runs', pattern: /^page\/([^/]+)\/([^/]+)$/, params: ['run', 'step'] },
  { id: 'night', title: words.runSummary, section: 'runs', pattern: /^run\/([^/]+)\/summary$/, params: ['run'] },
  { id: 'night', title: words.runSummary, section: 'runs', pattern: /^night\/([^/]+)$/, params: ['run'] },
  // The Prompts page's tabs and its Add a prompt flow (.plan/scheduling/plan.md S1, S3, S10, S13).
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts$/ },
  // prompts/queue is the chain's address from before it had that name.
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(chain|queue|waiting|add)$/, params: ['tab'] },
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(waiting)\/([^/]+)$/, params: ['tab', 'source'] },
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(waiting)\/([^/]+)\/([^/]+)$/, params: ['tab', 'source', 'name'] },
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(add)\/waiting\/([^/]+)\/([^/]+)$/, params: ['tab', 'source', 'name'] },
  // New run-again links serialize their step list; the history route below keeps old links working.
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(add)\/(history-list)\/([^/]+)\/([^/]+)$/, params: ['tab', 'history', 'run', 'steps'] },
  // steps: one step name, or several joined by commas (each encoded on its own), for history_steps.
  { id: 'prompts', title: words.prompts, section: 'prompts', pattern: /^prompts\/(add)\/history\/([^/]+)\/([^/]+)$/, params: ['tab', 'run', 'steps'] },
  { id: 'schedules', title: words.schedules, section: 'schedules', pattern: /^schedules$/ },
  { id: 'schedule-new', title: 'New schedule', section: 'schedules', pattern: /^schedules\/new$/ },
  { id: 'schedule-edit', title: 'Edit schedule', section: 'schedules', pattern: /^schedules\/([^/]+)\/edit$/, params: ['schedule'] },
  { id: 'schedule', title: words.schedule, section: 'schedules', pattern: /^schedules\/([^/]+)$/, params: ['schedule'] },
  { id: 'settings', title: words.settings, section: 'settings', pattern: /^settings$/ },
  { id: 'settings', title: words.settings, section: 'settings', pattern: /^settings\/(models)(?:\/(canvas))?$/, params: ['section', 'view'] },
  { id: 'settings', title: words.settings, section: 'settings', pattern: /^settings\/(schedule|appearance|budget|harness|logs|recurring|folders|server|sources|projects|assistant|mcp)$/, params: ['section'] },
  { id: 'project', title: 'Project', section: 'settings', pattern: /^project\/([^/]+)$/, params: ['project'] },
  { id: 'logs', title: words.activity, section: 'logs', pattern: /^activity$/ },
  { id: 'logs-run', title: words.activity, section: 'logs', pattern: /^activity\/run\/([^/]+)$/, params: ['run'] },
  { id: 'logs-step', title: words.activity, section: 'logs', pattern: /^activity\/step\/([^/]+)\/([^/]+)$/, params: ['run', 'step'] }
];

// The Prompts page is the first page: an empty address shows it, and so does the Tonight page of earlier versions.
export const firstPage = '#prompts';

function prompts(): Route {
  return { id: 'prompts', title: words.prompts, section: 'prompts', hash: firstPage, params: {}, unknown: false };
}

// An address that names no page keeps standing in the address bar, and the page says that nothing is there.
function notFound(hash: string): Route {
  return { id: 'not-found', title: 'Page not found', section: 'none', hash: hash.startsWith('#') ? hash : `#${hash}`, params: {}, unknown: true };
}

export const reportHash = (run: string, step: string) => `#run/${encodeURIComponent(run)}/${encodeURIComponent(step)}/report`;

export const projectHash = (id: string) => `#project/${encodeURIComponent(id)}`;

export type StepTab = 'answer' | 'report' | 'log';

// The address of a step, with the open tab when one is named.
export function stepHash(run: string, step: string, tab?: StepTab, rerun = false): string {
  return `#step/${encodeURIComponent(run)}/${encodeURIComponent(step)}${rerun ? '/rerun' : ''}${tab ? `/${tab}` : ''}`;
}

export type RunsAddress = { view?: 'prompts'; run?: string; step?: string; q?: string; status?: string; source?: string; in?: string; filter?: string };

const runsQuery = ['q', 'status', 'source', 'in', 'filter'] as const;

// The address of a view of Runs: By run, By prompt, or one prompt's details over By prompt.
export function runsHash(to: RunsAddress = {}): string {
  const path = ['runs', ...(to.view ? [to.view, ...(to.run && to.step ? [to.run, to.step] : [])] : [])];
  const query = runsQuery.filter((name) => to[name]).map((name) => `${name}=${encodeURIComponent(to[name]!)}`);
  return `#${path.map(encodeURIComponent).join('/')}${query.length ? `?${query.join('&')}` : ''}`;
}

// History was a tab of Prompts and Reports a page of its own before both became views of Runs.
// Activity was named Logs: its old addresses keep their path and filters.
// Projects was a page of its own before it became a section of Settings.
function moved(raw: string): string {
  if (raw === 'responses') return 'runs';
  if (raw === 'tonight') return 'prompts';
  if (raw === 'projects') return 'settings/projects';
  if (/^logs(?=$|[/?])/.test(raw)) return `activity${raw.slice(4)}`;
  const history = /^prompts\/history(?:\/([^/]+)(?:\/([^/]+))?)?$/.exec(raw);
  if (!history) return raw;
  const [run, step] = history.slice(1).map((part) => part && decodeURIComponent(part));
  return runsHash(step ? { view: 'prompts', run, step } : { view: 'prompts', in: run }).slice(1);
}

export function parseHash(hash: string): Route {
  // raw/<run>/<step> is the answer's address from before the step page showed it.
  let raw = hash.replace(/^#\/?/, '').replace(/^raw\/(?=[^/]+\/[^/]+$)/, 'step/');
  try { raw = moved(raw); } catch { return notFound(hash); }
  if (raw === '') return prompts();
  const queryAt = raw.indexOf('?');
  const path = queryAt < 0 ? raw : raw.slice(0, queryAt);
  if (queryAt >= 0 && path !== 'activity' && path !== 'runs' && !path.startsWith('runs/')) return notFound(hash);
  for (const definition of definitions) {
    const match = definition.pattern.exec(path);
    if (!match) continue;
    const params: Record<string, string> = {};
    try {
      // Runs takes only its own names from the query, so a query never changes what the path names.
      if (queryAt >= 0) {
        new URLSearchParams(raw.slice(queryAt + 1)).forEach((value, name) => {
          if (path === 'activity' || (runsQuery as readonly string[]).includes(name)) params[name] = value;
        });
      }
      definition.params?.forEach((name, index) => {
        if (match[index + 1] !== undefined) params[name] = decodeURIComponent(match[index + 1]);
      });
    } catch {
      return notFound(hash);
    }
    return {
      id: definition.id,
      title: definition.title,
      section: definition.section,
      hash: definition.id === 'night' ? `#run/${encodeURIComponent(params.run)}/summary` : definition.id === 'report' ? reportHash(params.run, params.step) : `#${raw}`,
      params,
      unknown: false
    };
  }
  return notFound(hash);
}

export type ModelsView = 'list' | 'canvas';

// The sections of Settings, each with its own address. Working hours is also plain #settings.
export const settingsSections = ['schedule', 'appearance', 'budget', 'harness', 'models', 'logs', 'recurring', 'folders', 'server', 'sources', 'projects', 'assistant', 'mcp'] as const;

export function settingsAddress(section: string, modelsView: ModelsView = 'list'): string {
  if (section === 'models') return modelsView === 'canvas' ? '#settings/models/canvas' : '#settings/models';
  return section === 'schedule' ? '#settings' : `#settings/${section}`;
}

export function settingsLocation(hash: string): { section: (typeof settingsSections)[number]; modelsView: ModelsView } {
  const route = parseHash(hash);
  const section = route.id === 'settings' ? settingsSections.find((id) => id === route.params.section) ?? 'schedule' : 'schedule';
  return { section, modelsView: route.params.view === 'canvas' ? 'canvas' : 'list' };
}

export type HashRouter = Readable<Route> & { start(): void; stop(): void; navigate(hash: string): void };

export function navigateHash(hash: string, browser: Window = window) {
  const anchor = browser.document.createElement('a');
  anchor.href = hash.startsWith('#') ? hash : `#${hash}`;
  anchor.hidden = true;
  anchor.tabIndex = -1;
  browser.document.body.append(anchor);
  anchor.click();
  anchor.remove();
}

// shown puts route on the page and ends when it is there. A page that has to be fetched first takes longer than a
// tick, and the place on the page is set only after it.
export function createHashRouter(browser: Window = window, shown: (route: Route) => Promise<void> = tick): HashRouter {
  const initial = parseHash(browser.location.hash);
  const state = writable(initial);
  const positions = new Map<string, number>();
  let previous = initial.hash;
  let started = false;
  let changeVersion = 0;

  function normalize(route: Route) {
    // An unknown address stays as it was typed, so that it can be corrected.
    if (route.unknown || browser.location.hash === route.hash || !browser.location.hash) return route;
    browser.history.replaceState(browser.history.state, '', `${browser.location.pathname}${browser.location.search}${route.hash}`);
    return route;
  }

  async function change() {
    const version = ++changeVersion;
    positions.set(previous, browser.scrollY);
    const from = parseHash(previous);
    const route = normalize(parseHash(browser.location.hash));
    // Another tab of the same step is the same page: the reader stays where they are.
    const sameStep = route.id === 'step' && from.id === 'step' && route.params.run === from.params.run && route.params.step === from.params.step;
    previous = route.hash;
    state.set(route);
    await shown(route);
    if (version !== changeVersion) return;
    if (sameStep) return;
    browser.scrollTo({ top: positions.get(route.hash) ?? 0, behavior: 'instant' });
  }

  return {
    subscribe: state.subscribe,
    start() {
      if (started) return;
      started = true;
      const route = normalize(parseHash(browser.location.hash));
      previous = route.hash;
      state.set(route);
      void shown(route);
      browser.addEventListener('hashchange', change);
    },
    stop() {
      if (!started) return;
      started = false;
      changeVersion++;
      browser.removeEventListener('hashchange', change);
    },
    navigate(hash: string) {
      navigateHash(hash, browser);
    }
  };
}
