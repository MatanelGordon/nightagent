// Part of the first load, so it stays tiny, and it lives outside src/sheep, which the build keeps out of that load.
// A reload keeps the history entry that the sheep page pushed, but the page itself is gone; stepping back off the
// entry makes the address bar and Back match what is shown. The mark carries the address it was made at: a page that
// copies the state on to another address (settings tabs, Activity, the search in Runs) must not be stepped back.
export function leaveSheepEntry(): void {
  const state = window.history.state;
  if (state?.nightagentSheep && state.nightagentSheepAt === window.location.href) window.history.back();
}
