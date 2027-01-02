// The address of a place in Moon mode, as plain text: no DOM, so address.test.ts can check it.
//
// The hash is the truth for what is on the page; `page` and `tab` in the query are its readable name.
//   ?ui=moon&page=runs&tab=drafts#prompts/waiting
// An address without a hash (?ui=moon&page=runs&tab=queue) is resolved once, and a hash that is there wins.
// Home is the address with neither. "runs" and "history" have new meanings here: page=runs is the queue and
// the drafts, and #runs is the past, which is the page History.
import type { Place } from './contracts';

const tabsOf = { runs: ['queue', 'drafts'], history: ['runs', 'reports'] } as Record<string, string[] | undefined>;
const has = <T extends object>(table: T, name: string | null): name is string & keyof T => Object.hasOwn(table, name ?? '');

// Each old or short name of `page=`, and where it leads. A page keeps the tab it is given.
const named: Record<string, Place> = {
  runs: { page: 'runs', tab: null }, history: { page: 'history', tab: null }, schedules: { page: 'schedules', tab: null },
  logs: { page: 'logs', tab: null }, projects: { page: 'settings', tab: null }, settings: { page: 'settings', tab: null },
  prompts: { page: 'runs', tab: 'drafts' }, queue: { page: 'runs', tab: 'queue' }, reports: { page: 'history', tab: 'reports' },
  activity: { page: 'logs', tab: null }
};

// Addresses from before: each is the same page as its new name (lib/router moved()).
const cleaned = (hash: string) => hash.replace(/^#\/?/, '').replace(/^raw\/(?=[^/]+\/[^/]+$)/, 'step/');
const rules: [RegExp, Place][] = [
  [/^prompts\/add(?:\/|$)/, { page: 'runs', tab: null }],
  [/^prompts\/waiting(?:\/|$)/, { page: 'runs', tab: 'drafts' }],
  [/^prompts\/history(?:\/|$)/, { page: 'history', tab: 'runs' }],
  [/^(?:prompts|tonight)(?:\/(?:chain|queue))?$/, { page: 'runs', tab: 'queue' }],
  [/^(?:reports|report\/[^/]+\/[^/]+|run\/[^/]+\/[^/]+\/report)$/, { page: 'history', tab: 'reports' }],
  [/^(?:runs|responses|run\/[^/]+|step\/[^/]+\/[^/]+|night\/[^/]+|page\/[^/]+\/[^/]+)(?:\/|$)/, { page: 'history', tab: 'runs' }],
  [/^schedules(?:\/|$)/, { page: 'schedules', tab: null }],
  [/^(?:activity|logs)(?:\/|$)/, { page: 'logs', tab: null }],
  // Projects was a page of its own before it became a section of Settings.
  [/^(?:projects$|settings(?:\/|$))/, { page: 'settings', tab: null }]
];

// The place a hash belongs to: null for no hash (the home), page "none" for an address that names no page.
export function placeOfHash(hash: string): Place | null {
  const raw = cleaned(hash);
  if (raw === '') return null;
  const path = raw.split('?')[0];
  const found = rules.find(([pattern]) => pattern.test(path));
  return found ? { ...found[1] } : { page: 'none', tab: null };
}

// The list of reports, a page of Moon mode only. The report of one step belongs to the same tab and is a page of the app.
export const isReportList = (hash: string): boolean => cleaned(hash).split('?')[0] === 'reports';

// The hash a place is written with. A page that was left with no tab opens its first one.
export function hashOfPlace(place: Place): string {
  switch (place.page) {
    case 'runs': return place.tab === 'drafts' ? '#prompts/waiting' : '#prompts';
    case 'history': return place.tab === 'reports' ? '#reports' : '#runs';
    case 'schedules': return '#schedules';
    case 'logs': return '#activity';
    case 'settings': return '#settings';
    default: return '';
  }
}

// The place an address names, and the hash that belongs to it. null is the home.
export function readPlace(at: { search: string; hash: string }): { place: Place; hash: string } | null {
  const typed = placeOfHash(at.hash);
  if (typed) return { place: typed, hash: at.hash.startsWith('#') ? at.hash : `#${at.hash}` };
  const asked = new URLSearchParams(at.search), name = asked.get('page');
  if (!has(named, name)) return null;
  const given = named[name], tabs = tabsOf[given.page], wanted = asked.get('tab');
  const tab = tabs ? (tabs.find((id) => id === wanted) ?? given.tab ?? tabs[0]) : null;
  const place: Place = { page: given.page, tab };
  return { place, hash: name === 'projects' ? '#settings/projects' : hashOfPlace(place) };
}

const same = (a: Place | null, b: Place) => !!a && a.page === b.page && a.tab === b.tab;

// The address of a place, or of the home with null. Everything else in the query stays (?ui=moon, ?force, ?sun=...).
// A hash that already belongs to the place stays as it is, so a run or a step keeps its own address.
export function moonAddress(at: { pathname: string; search: string; hash: string }, place: Place | null): string {
  const asked = new URLSearchParams(at.search), typed = placeOfHash(at.hash) ? at.hash : '';
  asked.delete('tab');
  let hash = '';
  if (place && place.page !== 'none') {
    asked.set('page', place.page);
    if (place.tab) asked.set('tab', place.tab);
    hash = same(placeOfHash(at.hash), place) ? typed : hashOfPlace(place);
  } else {
    asked.delete('page');
    if (place) hash = typed;
  }
  const text = asked.toString().replace(/=(?=&|$)/g, '').replaceAll('%2C', ',');
  return `${at.pathname}${text && `?${text}`}${hash}`;
}
