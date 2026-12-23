import { describe, expect, it, vi } from 'vitest';
import { createHashRouter, parseHash } from './index';

describe('parseHash', () => {
  it.each([
    ['', 'tonight', 'Tonight'],
    ['#tonight', 'tonight', 'Tonight'],
    ['#runs', 'runs', 'Runs'],
    ['#run/2026-12-21_2239', 'run', 'Run'],
    ['#step/run/1a-budget.md', 'step', 'Step'],
    ['#step/run/1a-budget.md/rerun', 'step', 'Step'],
    ['#report/run/1a-budget.md', 'report', 'Report'],
    ['#page/run/1a-budget.md', 'page', 'Page'],
    ['#raw/run/1a-budget.md', 'raw', 'Raw output'],
    ['#night/run', 'night', 'Night report'],
    ['#responses', 'responses', 'Reports'],
    ['#prompts', 'prompts', 'Prompts'],
    ['#schedules', 'schedules', 'Schedules'],
    ['#schedules/new', 'schedule-new', 'New schedule'],
    ['#schedules/release-watch', 'schedule', 'Schedule'],
    ['#schedules/release-watch/edit', 'schedule-edit', 'Edit schedule'],
    ['#settings', 'settings', 'Settings'],
    ['#logs', 'logs', 'Logs'],
    ['#logs/run/2026-12-21_2239', 'logs-run', 'Logs'],
    ['#logs/step/run/1a-budget.md', 'logs-step', 'Logs']
  ])('maps %s to %s', (hash, id, title) => {
    expect(parseHash(hash)).toMatchObject({ id, title, unknown: false });
  });

  it.each([
    ['#prompts', {}],
    ['#prompts/queue', { tab: 'queue' }],
    ['#prompts/waiting', { tab: 'waiting' }],
    ['#prompts/waiting/inbox', { tab: 'waiting', source: 'inbox' }],
    ['#prompts/history', { tab: 'history' }],
    ['#prompts/history/2026-12-21_2239', { tab: 'history', run: '2026-12-21_2239' }],
    ['#prompts/history/2026-12-21_2239/1a-budget.md', { tab: 'history', run: '2026-12-21_2239', step: '1a-budget.md' }],
    ['#prompts/add', { tab: 'add' }],
    ['#prompts/add/waiting/team%20share/notes%2Fa.md', { tab: 'add', source: 'team share', name: 'notes/a.md' }],
    ['#prompts/add/history/2026-12-21_2239/1a.md,2a.md', { tab: 'add', run: '2026-12-21_2239', steps: '1a.md,2a.md' }]
  ])('maps %s to the Prompts page with %o', (hash, params) => {
    expect(parseHash(hash)).toMatchObject({ id: 'prompts', section: 'prompts', unknown: false, params });
  });

  it('sends an unknown Prompts tab to Tonight', () => {
    expect(parseHash('#prompts/nope')).toMatchObject({ id: 'tonight', unknown: true });
  });

  it('falls back to Tonight for malformed encodings and unknown routes', () => {
    expect(parseHash('#nope')).toMatchObject({ id: 'tonight', unknown: true });
    expect(parseHash('#run/%E0%A4%A')).toMatchObject({ id: 'tonight', unknown: true });
  });
});

describe('createHashRouter', () => {
  it('normalizes an unknown address and publishes hash changes', () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/night/#unknown');
    const router = createHashRouter(window);
    const seen: string[] = [];
    const stop = router.subscribe(route => seen.push(route.id));
    router.start();
    expect(window.location.hash).toBe('#tonight');
    window.history.replaceState(null, '', '/night/#runs');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(seen.at(-1)).toBe('runs');
    router.stop();
    stop();
    scrollTo.mockRestore();
  });

  it('restores scroll for an address when navigating back', () => {
    const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    window.history.replaceState(null, '', '/#runs');
    const router = createHashRouter(window);
    router.start();
    Object.defineProperty(window, 'scrollY', { configurable: true, value: 240 });
    window.history.replaceState(null, '', '/#settings');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    window.history.replaceState(null, '', '/#runs');
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(scrollTo).toHaveBeenLastCalledWith({ top: 240, behavior: 'instant' });
    router.stop();
    scrollTo.mockRestore();
  });
});
