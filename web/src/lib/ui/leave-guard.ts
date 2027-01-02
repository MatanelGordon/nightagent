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

function changed(event: HashChangeEvent) {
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
  const guard = [...guards].reverse().find((item) => item.blocks(address));
  if (!guard || place === from) return;
  event.stopImmediatePropagation();
  undoing = { home: from, target: place, guard };
  window.history.go(from - place);
}

// A link to the address that is already shown replaces its entry, and the place is lost with it.
function visited() {
  if (window.location.hash !== address) return;
  const place = placeOf(window.history.state);
  if (place === null) mark(here); else here = place;
}

// Added when this file is loaded, so before the router starts: Chromium calls the listeners of window in the order
// they were added, and the router would already have removed the page.
window.addEventListener('hashchange', changed, { capture: true });
window.addEventListener('popstate', visited);

// pushEntry adds an entry without a change of the page. It gets a place of its own: with a copy of the place
// before it, Back would not count as a step and nobody would be asked.
export function pushEntry(hash: string) {
  here += 1;
  window.history.pushState({ ...window.history.state, [key]: here }, '', hash);
  address = window.location.hash;
}

// guardLeave returns what removes the guard.
export function guardLeave(guard: LeaveGuard): () => void {
  guards.push(guard);
  return () => { guards.splice(guards.indexOf(guard), 1); };
}
