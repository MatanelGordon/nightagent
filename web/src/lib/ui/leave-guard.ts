// What stands between the browser's Back button, or any other change of the address, and something unsaved.
// blocks says whether going to hash would lose something. ask then puts the question; to go on, it drops what is
// unsaved and sets the address to hash.
export type LeaveGuard = { blocks: (hash: string) => boolean; ask: (hash: string) => void };

// The one added last, such as a sheet on top of its page, is asked first.
const guards: LeaveGuard[] = [];
let restored: string | null = null;

function changed(event: HashChangeEvent) {
  const hash = window.location.hash;
  const back = restored;
  restored = null;
  // The address that was put back below: the page never left it.
  if (back !== null && hash === back) { event.stopImmediatePropagation(); return; }
  const guard = [...guards].reverse().find((item) => item.blocks(hash));
  const from = event.oldURL ? new URL(event.oldURL).hash : '';
  if (!guard || from === hash) return;
  event.stopImmediatePropagation();
  restored = from;
  window.location.hash = from;
  guard.ask(hash);
}

// Added when this file is loaded, so before the router starts: Chromium calls the listeners of window in the order
// they were added, and the router would already have removed the page.
window.addEventListener('hashchange', changed, { capture: true });

// guardLeave returns what removes the guard.
export function guardLeave(guard: LeaveGuard): () => void {
  guards.push(guard);
  return () => { guards.splice(guards.indexOf(guard), 1); };
}
