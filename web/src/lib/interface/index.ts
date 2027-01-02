// Which interface the page shows: the classic one or Moon mode. The choice lives in localStorage and is
// written only by a switch that happened; ?ui=moon or ?ui=classic decides for one visit and is never stored.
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

// The interface on the page. It can differ from the stored choice: ?ui= decides for one visit, another tab may
// have switched, and a Moon mode that could not load leaves the classic one.
let mounted: Interface = 'classic';
export const mountedInterface = (): Interface => mounted;
export function showInterface(next: Interface): void { mounted = next; }

// The browser may ask about unsaved changes first, and the person may stay. So the choice is stored when the page
// really goes. No event tells of a cancelled navigation, but the next one begins with a beforeunload of its own:
// the second one means that the switch did not happen.
let forget = (): void => undefined;
export function switchInterface(next: Interface, browser: Window = window): void {
  forget();
  let asked = 0;
  const gone = () => { forget(); rememberInterface(next, browser); };
  const leaving = () => { asked += 1; if (asked > 1) forget(); };
  forget = () => {
    browser.removeEventListener('pagehide', gone);
    browser.removeEventListener('beforeunload', leaving);
  };
  browser.addEventListener('pagehide', gone);
  browser.addEventListener('beforeunload', leaving);
  browser.location.assign(interfaceAddress(next, browser.location));
}
