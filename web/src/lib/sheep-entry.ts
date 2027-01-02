// Part of the first load, so it stays tiny, and it lives outside src/sheep, which the build keeps out of that load.
// A reload keeps the history entry that the sheep page pushed, but the page itself is gone; stepping back off the
// entry makes the address bar and Back match what is shown.
export function leaveSheepEntry(): void {
  if (window.history.state?.nightagentSheep) window.history.back();
}
