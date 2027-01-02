import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { render } from '@testing-library/svelte';
import { tick } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import { createHashRouter, parseHash, projectHash, runsHash, stepHash, settingsAddress, settingsLocation, settingsSections } from './index';
import RouterHarness from './RouterHarness.svelte';
import { goBack, goForward, visit } from '../ui/test-history';

const routerSource = readFileSync(resolve(process.cwd(), 'src/lib/router/index.ts'), 'utf8');

describe('parseHash', () => {
  it('does not import settings page types into the router library', () => {
    expect(routerSource).not.toContain('/pages/settings/');
  });

  it('only owns the settings locations it can return', () => {
    expect(routerSource).not.toContain('type SettingsSection');
    expect(routerSource).toMatch(/settingsLocation\(hash: string\): \{ section: \(typeof settingsSections\)\[number\]; modelsView: ModelsView \}/);
  });
  it.each([
    ['', 'prompts', 'Prompts'],
    ['#prompts/chain', 'prompts', 'Prompts'],
    ['#runs', 'runs', 'Runs'],
    ['#run/2026-12-21_2239', 'run', 'Run'],
    ['#step/run/1a-budget.md', 'step', 'Step'],
    ['#step/run/1a-budget.md/rerun', 'step', 'Step'],
    ['#report/run/1a-budget.md', 'report', 'Report'],
    ['#page/run/1a-budget.md', 'page', 'Page'],
    ['#raw/run/1a-budget.md', 'step', 'Step'],
    ['#night/run', 'night', 'Run summary'],
    ['#run/run/summary', 'night', 'Run summary'],
    ['#runs/prompts', 'runs', 'Runs'],
    ['#runs/prompts/run/1a-budget.md', 'runs', 'Runs'],
    ['#runs?filter=failed', 'runs', 'Runs'],
    ['#prompts', 'prompts', 'Prompts'],
    ['#schedules', 'schedules', 'Schedules'],
    ['#schedules/new', 'schedule-new', 'New schedule'],
    ['#schedules/release-watch', 'schedule', 'Schedule'],
    ['#schedules/release-watch/edit', 'schedule-edit', 'Edit schedule'],
    ['#project/web-shop', 'project', 'Project'],
    ['#settings/projects', 'settings', 'Settings'],
    ['#settings', 'settings', 'Settings'],
    ['#settings/sources', 'settings', 'Settings'],
    ['#settings/models', 'settings', 'Settings'],
    ['#settings/mcp', 'settings', 'Settings'],
    ['#settings/models/canvas', 'settings', 'Settings'],
    ['#activity', 'logs', 'Activity'],
    ['#activity/run/2026-12-21_2239', 'logs-run', 'Activity'],
    ['#activity/step/run/1a-budget.md', 'logs-step', 'Activity']
  ])('maps %s to %s', (hash, id, title) => {
    expect(parseHash(hash)).toMatchObject({ id, title, unknown: false });
  });

  it.each([
    ['#prompts', {}],
    ['#prompts/chain', { tab: 'chain' }],
    ['#prompts/queue', { tab: 'queue' }],
    ['#prompts/waiting', { tab: 'waiting' }],
    ['#prompts/waiting/team%20share/notes%2Fa.md', { tab: 'waiting', source: 'team share', name: 'notes/a.md' }],
    ['#prompts/waiting/inbox', { tab: 'waiting', source: 'inbox' }],
    ['#prompts/add', { tab: 'add' }],
    ['#prompts/add/waiting/team%20share/notes%2Fa.md', { tab: 'add', source: 'team share', name: 'notes/a.md' }],
    ['#prompts/add/history-list/2026-12-21_2239/%5B%221a-fix%2Ctests.md%22%2C%222a-%25%23%20%D7%A9%D7%9C%D7%95%D7%9D.md%22%5D', { tab: 'add', history: 'history-list', run: '2026-12-21_2239', steps: '["1a-fix,tests.md","2a-%# שלום.md"]' }],
    ['#prompts/add/history/2026-12-21_2239/1a.md,2a.md', { tab: 'add', run: '2026-12-21_2239', steps: '1a.md,2a.md' }]
  ])('maps %s to the Prompts page with %o', (hash, params) => {
    expect(parseHash(hash)).toMatchObject({ id: 'prompts', section: 'prompts', unknown: false, params });
  });

  it.each([
    ['#runs', {}],
    ['#runs?filter=week', { filter: 'week' }],
    ['#runs/prompts', { view: 'prompts' }],
    ['#runs/prompts?q=two%20words&status=failed&source=inbox&in=2026-12-21_2239', { view: 'prompts', q: 'two words', status: 'failed', source: 'inbox', in: '2026-12-21_2239' }],
    ['#runs/prompts/2026-12-21_2239/1a%20budget.md?q=budget', { view: 'prompts', run: '2026-12-21_2239', step: '1a budget.md', q: 'budget' }],
    // A query never changes what the path names.
    ['#runs/prompts/r/s.md?run=other&step=other', { view: 'prompts', run: 'r', step: 's.md' }],
    ['#runs?view=prompts&filter=week', { filter: 'week' }],
    ['#runs/prompts?run=other&step=other&q=budget', { view: 'prompts', q: 'budget' }]
  ])('maps %s to Runs with %o', (hash, params) => {
    expect(parseHash(hash)).toMatchObject({ id: 'runs', section: 'runs', unknown: false, hash });
    // Nothing but these: a name that Runs does not know in the query opens no other view and no details.
    expect(parseHash(hash).params).toEqual(params);
  });

  // History was a tab of Prompts and Reports a page: their addresses lead to the view of Runs that took their place.
  it.each([
    ['#prompts/history', '#runs/prompts', { view: 'prompts' }],
    ['#prompts/history/2026-12-21_2239', '#runs/prompts?in=2026-12-21_2239', { view: 'prompts', in: '2026-12-21_2239' }],
    ['#prompts/history/2026-12-21_2239/1a%20budget.md', '#runs/prompts/2026-12-21_2239/1a%20budget.md', { view: 'prompts', run: '2026-12-21_2239', step: '1a budget.md' }],
    ['#responses', '#runs', {}]
  ])('leads %s to %s', (old, hash, params) => {
    expect(parseHash(old)).toMatchObject({ id: 'runs', section: 'runs', unknown: false, hash, params });
  });

  it('keeps Run again of a past prompt on the Prompts page', () => {
    for (const hash of ['#prompts/add/history/r/1a.md', '#prompts/add/history-list/r/%5B%221a.md%22%5D']) expect(parseHash(hash)).toMatchObject({ id: 'prompts', hash });
  });

  it('writes the addresses of Runs without what is empty', () => {
    expect(runsHash()).toBe('#runs');
    expect(runsHash({ filter: 'failed' })).toBe('#runs?filter=failed');
    expect(runsHash({ view: 'prompts', q: '', status: '', source: '', in: '' })).toBe('#runs/prompts');
    expect(runsHash({ view: 'prompts', in: '2026-12-21_2239' })).toBe('#runs/prompts?in=2026-12-21_2239');
    expect(runsHash({ view: 'prompts', q: 'two words & more', status: 'failed', source: 'team share' })).toBe('#runs/prompts?q=two%20words%20%26%20more&status=failed&source=team%20share');
    expect(runsHash({ view: 'prompts', run: 'r 1', step: 'notes/a.md', q: 'a' })).toBe('#runs/prompts/r%201/notes%2Fa.md?q=a');
    for (const to of [{ view: 'prompts' as const, run: 'r 1', step: 'notes/a.md', q: 'two words', status: 'done', source: 'inbox' }, { filter: 'week' }]) {
      expect(parseHash(runsHash(to)).params).toEqual(to);
    }
  });

  it('keeps report and answer routes under Runs', () => {
    for (const hash of ['#step/run/p.md', '#report/run/p.md', '#run/run/p.md/report', '#raw/run/p.md']) expect(parseHash(hash).section).toBe('runs');
    expect(parseHash('#report/run/p.md').hash).toBe('#run/run/p.md/report');
    expect(parseHash('#raw/run/p%20q.md').hash).toBe('#step/run/p%20q.md');
    expect(parseHash('#raw/run').unknown).toBe(true);
  });

  it('gives a project its own address under Settings, and #projects still leads to the section', () => {
    expect(projectHash('web shop')).toBe('#project/web%20shop');
    expect(parseHash(projectHash('web shop'))).toMatchObject({ id: 'project', section: 'settings', hash: '#project/web%20shop', params: { project: 'web shop' } });
    expect(parseHash('#project/a/b').unknown).toBe(true);
    expect(parseHash('#project').unknown).toBe(true);
    expect(parseHash('#projects')).toMatchObject({ id: 'settings', hash: '#settings/projects', params: { section: 'projects' } });
  });

  it('gives each tab of a step an address, next to the report page and the rerun address', () => {
    expect(stepHash('r 1', 'p q.md')).toBe('#step/r%201/p%20q.md');
    expect(stepHash('run', 'p.md', 'report')).toBe('#step/run/p.md/report');
    expect(stepHash('run', 'p.md', 'log', true)).toBe('#step/run/p.md/rerun/log');
    for (const tab of ['answer', 'report', 'log'] as const) {
      expect(parseHash(stepHash('run', 'p q.md', tab))).toMatchObject({ id: 'step', hash: `#step/run/p%20q.md/${tab}`, params: { run: 'run', step: 'p q.md', tab } });
    }
    expect(parseHash('#step/run/p.md').params).toEqual({ run: 'run', step: 'p.md' });
    expect(parseHash('#step/run/p.md/rerun').params).toEqual({ run: 'run', step: 'p.md', rerun: 'rerun' });
    expect(parseHash('#step/run/p.md/rerun/answer').params).toEqual({ run: 'run', step: 'p.md', rerun: 'rerun', tab: 'answer' });
    expect(parseHash('#raw/run/p.md').params).toEqual({ run: 'run', step: 'p.md' });
    expect(parseHash('#run/run/p.md/report')).toMatchObject({ id: 'report', params: { run: 'run', step: 'p.md' } });
    for (const hash of ['#step/run/p.md/other', '#step/run/p.md/answer/rerun', '#step/run/p.md/log/log']) expect(parseHash(hash).unknown).toBe(true);
  });

  it('redirects old run summary addresses', () => {
    expect(parseHash('#night/run').hash).toBe('#run/run/summary');
  });

  it('names the addressed Settings section, and no other', () => {
    expect(parseHash('#settings').params).toEqual({});
    expect(parseHash('#settings/sources')).toMatchObject({ section: 'settings', params: { section: 'sources' } });
    expect(parseHash('#settings/models')).toMatchObject({ section: 'settings', params: { section: 'models' } });
    expect(parseHash('#settings/models/canvas')).toMatchObject({ section: 'settings', params: { section: 'models', view: 'canvas' } });
    expect(parseHash('#settings/nope')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
  });

  // Projects was a page of its own for one release: the owner chose a section of Settings.
  it('leads the Projects page of the earlier version to its section of Settings', () => {
    expect(parseHash('#projects')).toMatchObject({ id: 'settings', section: 'settings', hash: '#settings/projects', params: { section: 'projects' }, unknown: false });
    expect(parseHash('#settings/projects')).toMatchObject({ id: 'settings', section: 'settings', params: { section: 'projects' } });
    expect(settingsSections).toContain('projects');
    expect(parseHash('#projects/shop')).toMatchObject({ id: 'not-found', unknown: true });
  });

  it('builds and reads the Settings section and model view in one place', () => {
    expect(settingsAddress('models', 'list')).toBe('#settings/models');
    expect(settingsAddress('models', 'canvas')).toBe('#settings/models/canvas');
    expect(settingsAddress('schedule')).toBe('#settings');
    for (const id of settingsSections.filter((id) => id !== 'schedule' && id !== 'models')) {
      expect(settingsAddress(id)).toBe(`#settings/${id}`);
      expect(settingsLocation(`#settings/${id}`).section).toBe(id);
    }
    expect(settingsLocation('#settings/schedule').section).toBe('schedule');
    expect(settingsLocation('#settings/models/canvas')).toEqual({ section: 'models', modelsView: 'canvas' });
    expect(settingsLocation('#settings/models')).toEqual({ section: 'models', modelsView: 'list' });
  });

  it('accepts a query on the Activity page and on the views of Runs only', () => {
    expect(parseHash('#activity?range=six-hours&sources=system,ui&from=2026-12-21T20%3A00%3A00.000Z&to=2026-12-21T22%3A00%3A00.000Z')).toMatchObject({
      id: 'logs',
      section: 'logs',
      unknown: false,
      params: {
        range: 'six-hours',
        sources: 'system,ui',
        from: '2026-12-21T20:00:00.000Z',
        to: '2026-12-21T22:00:00.000Z'
      }
    });
    expect(parseHash('#activity/run/r1?range=hour')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
    expect(parseHash('#activity/step/r1/a.md?range=hour')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
    expect(parseHash('#run/r1?filter=failed')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
    expect(parseHash('#settings?q=a')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
  });

  it('leads every address of the Logs page of earlier versions to Activity, with its filters', () => {
    expect(parseHash('#logs')).toMatchObject({ id: 'logs', hash: '#activity', unknown: false });
    expect(parseHash('#logs?range=hour&sources=system,ui')).toMatchObject({ id: 'logs', hash: '#activity?range=hour&sources=system,ui', params: { range: 'hour', sources: 'system,ui' } });
    expect(parseHash('#logs/run/r1')).toMatchObject({ id: 'logs-run', hash: '#activity/run/r1', params: { run: 'r1' } });
    expect(parseHash('#logs/step/r1/a.md')).toMatchObject({ id: 'logs-step', hash: '#activity/step/r1/a.md', params: { run: 'r1', step: 'a.md' } });
    expect(parseHash('#logsx')).toMatchObject({ id: 'not-found', hash: '#logsx', unknown: true });
  });

  it('finds no page for an unknown Prompts tab', () => {
    expect(parseHash('#prompts/nope')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
  });

  it('finds no page for malformed encodings and unknown routes, and sends the Tonight page of earlier versions to Prompts', () => {
    expect(parseHash('#nope')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
    expect(parseHash('#tonight')).toMatchObject({ id: 'prompts', hash: '#prompts', unknown: false });
    expect(parseHash('#run/%E0%A4%A')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
    expect(parseHash('#prompts/history/%E0%A4%A')).toMatchObject({ id: 'not-found', section: 'none', unknown: true });
  });
});

describe('createHashRouter', () => {
  it('keeps the LLM models address through reload and Back and Forward', async () => {
    window.history.replaceState(null, '', '/#prompts');
    await visit('#runs', '#settings/models', '#settings/models/canvas', '#settings/sources');
    const seen: Array<{ hash: string; section?: string }> = [];
    let router = createHashRouter(window);
    let stop = router.subscribe((route) => seen.push({ hash: route.hash, section: route.params.section }));
    router.start();
    expect(seen.at(-1)).toEqual({ hash: '#settings/sources', section: 'sources' });

    await goBack();
    expect(seen.at(-1)).toEqual({ hash: '#settings/models/canvas', section: 'models' });
    router.stop();
    stop();

    router = createHashRouter(window);
    stop = router.subscribe((route) => seen.push({ hash: route.hash, section: route.params.section }));
    router.start();
    expect(seen.at(-1)).toEqual({ hash: '#settings/models/canvas', section: 'models' });
    await goForward();
    expect(seen.at(-1)).toEqual({ hash: '#settings/sources', section: 'sources' });
    router.stop();
    stop();
  });

  it('writes the new address of History and of Reports into the address bar', async () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/#prompts/history/r1');
    const router = createHashRouter(window);
    router.start();
    expect(window.location.hash).toBe('#runs/prompts?in=r1');
    for (const [old, now] of [['#prompts/history/r1/1a-x.md', '#runs/prompts/r1/1a-x.md'], ['#prompts/history', '#runs/prompts'], ['#responses', '#runs'], ['#projects', '#settings/projects']]) {
      window.history.replaceState(null, '', `/${old}`);
      window.dispatchEvent(new HashChangeEvent('hashchange'));
      expect(window.location.hash).toBe(now);
    }
    await tick();
    router.stop();
    scrollTo.mockRestore();
  });

  it('leaves an unknown address as it was typed and publishes hash changes', async () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/night/#unknown');
    const router = createHashRouter(window);
    const seen: string[] = [];
    const stop = router.subscribe(route => seen.push(route.id));
    router.start();
    expect(window.location.hash).toBe('#unknown');
    expect(seen.at(-1)).toBe('not-found');
    window.history.replaceState(null, '', '/night/#runs');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(seen.at(-1)).toBe('runs');
    await tick();
    router.stop();
    stop();
    scrollTo.mockRestore();
  });

  it('restores scroll after the destination DOM is rendered', async () => {
    let position = 0;
    vi.spyOn(window, 'scrollTo').mockImplementation((options?: ScrollToOptions | number, y?: number) => {
      const top = typeof options === 'number' ? (y ?? 0) : (options?.top ?? 0);
      position = document.querySelector('[data-page="long"]') ? top : Math.min(top, 0);
    });
    Object.defineProperty(window, 'scrollY', { configurable: true, get: () => position });
    window.history.replaceState(null, '', '/#runs');
    const router = createHashRouter(window);
    render(RouterHarness, { router });
    router.start();
    await tick();
    position = 240;
    window.history.replaceState(null, '', '/#settings');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await tick();
    window.history.replaceState(null, '', '/#runs');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await tick();
    expect(position).toBe(240);
    router.stop();
  });

  it('leaves the place on the page alone between the tabs of one step', async () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/#step/r/1a-work.md/answer');
    const router = createHashRouter(window);
    router.start();
    for (const hash of ['#step/r/1a-work.md/log', '#step/r/1a-work.md/answer']) {
      window.history.replaceState(null, '', `/${hash}`);
      window.dispatchEvent(new HashChangeEvent('hashchange'));
      await tick();
      await tick();
    }
    expect(scrollTo).not.toHaveBeenCalled();
    window.history.replaceState(null, '', '/#step/r/1b-other.md/log');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await tick();
    await tick();
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: 'instant' });
    router.stop();
    scrollTo.mockRestore();
  });

  it('sets the place on the page only once the page is shown, and tells the first route too', async () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/#runs');
    const asked: string[] = [];
    let arrived = () => undefined as void;
    const router = createHashRouter(window, (route) => {
      asked.push(route.hash);
      return new Promise<void>((resolve) => { arrived = resolve; });
    });
    router.start();
    expect(asked).toEqual(['#runs']);
    window.history.replaceState(null, '', '/#settings');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    await tick();
    expect(asked).toEqual(['#runs', '#settings']);
    expect(scrollTo).not.toHaveBeenCalled();
    arrived();
    await tick();
    expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: 'instant' });
    router.stop();
    scrollTo.mockRestore();
  });
});
