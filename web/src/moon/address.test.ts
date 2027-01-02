import { describe, expect, it } from 'vitest';
import type { Place } from './contracts';
import { hashOfPlace, isReportList, moonAddress, placeOfHash, readPlace } from './address';

const at = (text: string) => { const url = new URL(text, 'https://moon.test/'); return readPlace(url); };
const is = (text: string, page: string, tab: string | null = null) => expect(at(text)?.place, text).toEqual({ page, tab });
const p = (page: string, tab: string | null = null) => ({ page, tab }) as Place;

describe('an address read as a place (the prototype address.test.js)', () => {
  it('opens the four pages, on the first tab when none is named', () => {
    is('?page=runs', 'runs', 'queue'); is('?page=runs&tab=drafts', 'runs', 'drafts'); is('?page=runs&tab=queue', 'runs', 'queue');
    is('?page=history', 'history', 'runs'); is('?page=history&tab=reports', 'history', 'reports');
    for (const name of ['schedules', 'logs']) is(`?page=${name}`, name);
    is('?ui=moon&page=runs&tab=nonsense', 'runs', 'queue'); is('?page=logs&tab=queue', 'logs');
  });

  it('opens Settings at its section Projects for the page that Projects was', () => {
    expect(at('?ui=moon&page=projects')).toEqual({ place: p('settings'), hash: '#settings/projects' });
    expect(at('#projects')?.place).toEqual(p('settings'));
    expect(at('?page=projects#settings/models')?.hash).toBe('#settings/models');
  });

  it('gives "runs" and "history" their new meaning in page=, and #runs the past', () => {
    is('?page=runs', 'runs', 'queue');
    is('#runs', 'history', 'runs');
    is('?page=history', 'history', 'runs');
  });

  it('reads every alias of page= and the hash of the same old name', () => {
    const table: Record<string, [string, string | null]> = { prompts: ['runs', 'drafts'], queue: ['runs', 'queue'], reports: ['history', 'reports'], activity: ['logs', null] };
    for (const [old, [page, tab]] of Object.entries(table)) is(`?page=${old}`, page, tab);
    is('#prompts', 'runs', 'queue'); is('#reports', 'history', 'reports'); is('#activity', 'logs');
  });

  it('takes nothing and nonsense as the home', () => {
    for (const text of ['', '#', '?page=', '?page=toString', '?page=constructor', '?tab=queue', '?page=Runs', '?ui=moon', '?page=none']) expect(at(text), text).toBeNull();
  });

  it('lets a hash win over page and tab', () => {
    is('?page=logs&tab=x#prompts', 'runs', 'queue');
    is('?ui=moon&page=runs&tab=queue#prompts/waiting', 'runs', 'drafts');
    expect(at('?page=runs#schedules')?.hash).toBe('#schedules');
  });

  it('resolves an address without a hash to the hash of its place', () => {
    expect(at('?ui=moon&page=runs&tab=queue')).toEqual({ place: p('runs', 'queue'), hash: '#prompts' });
    expect(at('?page=runs&tab=drafts')?.hash).toBe('#prompts/waiting');
    expect(at('?page=history&tab=reports')?.hash).toBe('#reports');
    expect(at('?page=settings')).toEqual({ place: p('settings'), hash: '#settings' });
  });

  it('keeps a hash that is typed as it is, and an unknown one as the page "none"', () => {
    expect(at('#step/a/b/report')).toEqual({ place: p('history', 'runs'), hash: '#step/a/b/report' });
    expect(at('#nonsense/here')).toEqual({ place: p('none'), hash: '#nonsense/here' });
    expect(at('?page=runs#nonsense')?.place).toEqual(p('none'));
  });
});

// Every row of the table of plan 2.4: the hash, its place, and the hash that place is written with.
const rows: [string, Place, string][] = [
  ['#prompts', p('runs', 'queue'), '#prompts'], ['#prompts/chain', p('runs', 'queue'), '#prompts'], ['#prompts/queue', p('runs', 'queue'), '#prompts'],
  ['#prompts/waiting', p('runs', 'drafts'), '#prompts/waiting'], ['#prompts/waiting/src', p('runs', 'drafts'), '#prompts/waiting'], ['#prompts/waiting/src/a.md', p('runs', 'drafts'), '#prompts/waiting'],
  ['#prompts/add', p('runs'), '#prompts'], ['#prompts/add/waiting/src/a.md', p('runs'), '#prompts'], ['#prompts/add/history/r1/s1', p('runs'), '#prompts'],
  ['#runs', p('history', 'runs'), '#runs'], ['#runs/prompts', p('history', 'runs'), '#runs'], ['#runs?q=x', p('history', 'runs'), '#runs'], ['#run/r1', p('history', 'runs'), '#runs'],
  ['#run/r1/summary', p('history', 'runs'), '#runs'], ['#step/r1/s1', p('history', 'runs'), '#runs'], ['#step/r1/s1/report', p('history', 'runs'), '#runs'],
  ['#night/r1', p('history', 'runs'), '#runs'], ['#page/r1/s1', p('history', 'runs'), '#runs'],
  ['#reports', p('history', 'reports'), '#reports'], ['#run/r1/s1/report', p('history', 'reports'), '#reports'], ['#report/r1/s1', p('history', 'reports'), '#reports'],
  ['#schedules', p('schedules'), '#schedules'], ['#schedules/new', p('schedules'), '#schedules'], ['#schedules/s1/edit', p('schedules'), '#schedules'],
  ['#activity', p('logs'), '#activity'], ['#activity/run/r1', p('logs'), '#activity'], ['#logs', p('logs'), '#activity'], ['#logs/run/r1', p('logs'), '#activity'],
  ['#projects', p('settings'), '#settings'], ['#settings/projects', p('settings'), '#settings'],
  ['#settings', p('settings'), '#settings'], ['#settings/models/canvas', p('settings'), '#settings']
];

describe('the table of places', () => {
  it.each(rows)('%s belongs to %j and is written as %s', (hash, place, written) => {
    expect(placeOfHash(hash)).toEqual(place);
    expect(hashOfPlace(place)).toBe(written);
    // And back: what is written is the same place.
    expect(placeOfHash(written)).toEqual(place.page === 'runs' || place.page === 'history' ? { page: place.page, tab: place.tab ?? 'queue' } : place);
  });

  it('writes the first tab of a page that was left with none, and nothing for no page', () => {
    expect(hashOfPlace(p('runs'))).toBe('#prompts');
    expect(hashOfPlace(p('history'))).toBe('#runs');
    expect(hashOfPlace(p('none'))).toBe('');
  });

  it('knows the addresses from before the router moved them', () => {
    for (const [old, place] of [['#tonight', p('runs', 'queue')], ['#responses', p('history', 'runs')], ['#prompts/history/r1', p('history', 'runs')], ['#raw/r1/s1', p('history', 'runs')]] as const) expect(placeOfHash(old), old).toEqual(place);
  });

  it('knows a hash without its #, and with the slash of #/', () => {
    expect(placeOfHash('runs')).toEqual(p('history', 'runs'));
    expect(placeOfHash('#/schedules')).toEqual(p('schedules'));
  });

  it('takes garbage as no page, and nothing as the home', () => {
    for (const hash of ['#', '', '#/']) expect(placeOfHash(hash), hash).toBeNull();
    for (const hash of ['#nonsense', '#runsx', '#prompts/nope', '#run/', '#step/r1', '#schedulesx', '#activityx', '#%E0%A4%A', '#<script>', '#__proto__', '#settingsx', '#projects/x', '#report/r1']) expect(placeOfHash(hash), hash).toEqual(p('none'));
  });

  it('knows the list of reports from the report of one step', () => {
    for (const hash of ['#reports', '#/reports', 'reports']) expect(isReportList(hash), hash).toBe(true);
    for (const hash of ['#report/r1/s1', '#run/r1/s1/report', '#runs', '#reportsx', '#report/%E0%A4%A/s1', '']) expect(isReportList(hash), hash).toBe(false);
  });

  it('never throws on what is typed', () => {
    for (const text of ['?page=%E0%A4%A', '?%&=&page', '?page=runs&page=logs', '?tab=drafts&page=runs']) expect(() => at(text), text).not.toThrow();
    is('?tab=drafts&page=runs', 'runs', 'drafts');
  });
});

describe('the address written for a place', () => {
  const here = { pathname: '/', search: '?ui=moon', hash: '' };

  it('is the home without a hash, and keeps the other parameters', () => {
    expect(moonAddress(here, null)).toBe('/?ui=moon');
    expect(moonAddress({ pathname: '/app/', search: '?ui=moon&force&nowebgl&sun=-0.9,0.3,0.3&page=runs&tab=drafts', hash: '#prompts/waiting' }, null)).toBe('/app/?ui=moon&force&nowebgl&sun=-0.9,0.3,0.3');
    expect(moonAddress({ pathname: '/', search: '', hash: '' }, null)).toBe('/');
  });

  it('names the page and tab and writes the hash, as in the example of the plan', () => {
    expect(moonAddress(here, p('runs', 'drafts'))).toBe('/?ui=moon&page=runs&tab=drafts#prompts/waiting');
    expect(moonAddress(here, p('runs', 'queue'))).toBe('/?ui=moon&page=runs&tab=queue#prompts');
    expect(moonAddress(here, p('history', 'reports'))).toBe('/?ui=moon&page=history&tab=reports#reports');
    expect(moonAddress(here, p('logs'))).toBe('/?ui=moon&page=logs#activity');
    expect(moonAddress(here, p('settings'))).toBe('/?ui=moon&page=settings#settings');
  });

  it('drops the old tab when the page has none, and keeps a deeper hash of the same place', () => {
    expect(moonAddress({ pathname: '/', search: '?ui=moon&page=runs&tab=drafts', hash: '#schedules' }, p('schedules'))).toBe('/?ui=moon&page=schedules#schedules');
    expect(moonAddress({ pathname: '/', search: '?ui=moon', hash: '#step/r1/s1/report' }, p('history', 'runs'))).toBe('/?ui=moon&page=history&tab=runs#step/r1/s1/report');
    expect(moonAddress({ pathname: '/', search: '?ui=moon&page=runs&tab=queue', hash: '#prompts/waiting/src/a.md' }, p('runs', 'drafts'))).toBe('/?ui=moon&page=runs&tab=drafts#prompts/waiting/src/a.md');
  });

  it('keeps the hash as typed for a page that is not there, and writes no page name', () => {
    expect(moonAddress({ pathname: '/', search: '?ui=moon&page=runs', hash: '#nonsense' }, p('none'))).toBe('/?ui=moon#nonsense');
  });

  it('is read back as the same place, and keeps everything else', () => {
    for (const [, place, written] of rows) {
      const address = moonAddress({ pathname: '/', search: '?ui=moon&force', hash: written }, place);
      const url = new URL(address, 'https://moon.test/');
      // A page written with no tab is read on its first tab.
      const first = place.page === 'runs' ? 'queue' : 'runs';
      expect(readPlace(url)?.place, address).toEqual(place.tab === null && (place.page === 'runs' || place.page === 'history') ? { page: place.page, tab: first } : place);
      expect(url.searchParams.get('ui')).toBe('moon');
      expect(url.searchParams.has('force')).toBe(true);
    }
  });
});
