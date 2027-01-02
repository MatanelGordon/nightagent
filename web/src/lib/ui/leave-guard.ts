// What stands between the browser's Back and Forward, or any other change of the address, and something unsaved.
// blocks says whether going to hash would lose something. ask then puts the question; to go on, it drops what is
// unsaved and calls go.
export type LeaveGuard = { blocks: (hash: string) => boolean; ask: (go: () => void) => void };

// The one added last, such as a sheet on top of its page, is asked first.
const guards: LeaveGuard[] = [];

// Every history entry carries its place in the history. So a step that must wait for an answer is undone, and later
// repeated, by going back or forward: no entry is added, and Back and Forward work as if nobody had asked.
const key = 'nightagentEntry';
const placeOf = (state: unknown) => {
  const place = (state as Record<string, unknown> | null)?.[key];
  return typeof place === 'number' ? place : null;
};
function mark(place: number) { window.history.replaceState({ ...window.history.state, [key]: place }, ''); }

let here = placeOf(window.history.state) ?? 0;
let address = window.location.hash;
// undoing is a step on its way back to home, where the page still is.
let undoing: { home: number; target: number; guard: LeaveGuard } | null = null;
mark(here);

// Chromium sends no hashchange for a step in the history to an entry whose query differs as well, other browsers do.
// Moon mode names its pages in the query, so it says here that such a step was taken; a second telling is dropped.
// The browser tells of a step before the next one, or not at all, so what was told is forgotten at the next popstate.
let told: string | null = null;
export function stepTaken() {
  told = window.location.hash;
  window.dispatchEvent(new HashChangeEvent('hashchange'));
}

function changed(event: HashChangeEvent) {
  if (event.isTrusted && told !== null) {
    const again = told === window.location.hash;
    told = null;
    if (again) { event.stopImmediatePropagation(); return; }
  }
  let place = placeOf(window.history.state);
  // Only an entry that was just added has no place yet.
  if (place === null) { place = here + 1; mark(place); }
  const from = here;
  here = place;
  address = window.location.hash;

  if (undoing) {
    event.stopImmediatePropagation();
    if (place !== undoing.home) {
      // Back was pressed once more before the first step was undone: the way home is still coming, and falls short.
      if (Math.abs(place - undoing.home) > Math.abs(from - undoing.home)) undoing.target = place;
      else window.history.go(undoing.home - place);
      return;
    }
    const { home, target, guard } = undoing;
    undoing = null;
    guard.ask(() => window.history.go(target - home));
    return;
  }
  // An empty address is a place too: a page that compares it with its own '' (going nowhere) would not ask.
  const guard = [...guards].reverse().find((item) => item.blocks(address || '#'));
  if (!guard || place === from) return;
  event.stopImmediatePropagation();
  undoing = { home: from, target: place, guard };
  window.history.go(from - place);
}

// A link to the address that is already shown replaces its entry, and the place is lost with it.
function visited() {
  told = null;
  if (window.location.hash !== address) return;
  const place = placeOf(window.history.state);
  if (place === null) mark(here); else here = place;
}

// Added when this file is loaded, so before the router starts: Chromium calls the listeners of window in the order
// they were added, and the router would already have removed the page.
window.addEventListener('hashchange', changed, { capture: true });
window.addEventListener('popstate', visited);

// guardLeave returns what removes the guard.
export function guardLeave(guard: LeaveGuard): () => void {
  guards.push(guard);
  return () => { guards.splice(guards.indexOf(guard), 1); };
}
