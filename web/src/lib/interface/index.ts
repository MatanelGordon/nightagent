// Which interface the page shows: the classic one or Moon mode. The choice lives in localStorage and is
// written only by a switch; ?ui=moon or ?ui=classic decides for one visit and is never stored.
// This file is in the entry chunk: keep it small and free of imports.

export type Interface = 'classic' | 'moon';
export const interfaceKey = 'nightagent.interface';

export function chosenInterface(search: string, stored: string | null): Interface {
  const asked = new URLSearchParams(search).get('ui');
  if (asked === 'moon' || asked === 'classic') return asked;
  return stored === 'moon' ? 'moon' : 'classic';
}

// null when storage is refused or missing: the caller then shows the classic interface.
export function storedInterface(browser: Window = window): string | null {
  try {
    return browser.localStorage.getItem(interfaceKey);
  } catch {
    return null;
  }
}

// A refused write only means the choice is not kept; the switch itself still loads the other interface.
export function rememberInterface(next: Interface, browser: Window = window): void {
  try {
    browser.localStorage.setItem(interfaceKey, next);
  } catch {
    // storage refused
  }
}

// Classic drops ui, page and tab (Moon's own address parts) and turns #reports into #runs; Moon sets ui=moon.
export function interfaceAddress(next: Interface, at: Pick<Location, 'pathname' | 'search' | 'hash'>): string {
  const query = new URLSearchParams(at.search);
  let hash = at.hash;
  if (next === 'classic') {
    for (const name of ['ui', 'page', 'tab']) query.delete(name);
    hash = hash.replace(/^#reports(?=$|[/?&])/, '#runs');
  } else {
    query.set('ui', 'moon');
  }
  const search = query.toString();
  return at.pathname + (search ? `?${search}` : '') + hash;
}

export function switchInterface(next: Interface, browser: Window = window): void {
  rememberInterface(next, browser);
  browser.location.assign(interfaceAddress(next, browser.location));
}
