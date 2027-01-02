// What a sheet does when it is closed or left with something typed in it, shared by the sheets of the projects.
// The sheet keeps the state; this holds the steps.
export type LeaveSheet = {
  // Something typed that is not saved.
  dirty: () => boolean;
  // While the answer of a save is awaited nothing may close the sheet.
  busy: () => boolean;
  sheet: () => HTMLElement | null;
  close: () => void;
  // Opens or closes the question "Discard what you typed?".
  question: (open: boolean) => void;
};

export function leaveSheet(host: LeaveSheet) {
  let pending: (() => void) | null = null;

  function ask(go: () => void) {
    if (host.busy()) return;
    pending = go;
    host.question(true);
  }
  return {
    ask,
    requestClose() {
      if (host.busy()) return;
      pending = null;
      if (host.dirty()) host.question(true); else host.close();
    },
    beforeUnload(event: BeforeUnloadEvent) { if (host.dirty()) event.preventDefault(); },
    // A link or a tab outside the sheet is not followed before the question is answered.
    navigate(event: MouseEvent) {
      if (!host.dirty()) return;
      const target = (event.target as Element | null)?.closest<HTMLElement>('a[href^="#"], button[role="tab"]');
      if (!target || host.sheet()?.contains(target)) return;
      event.preventDefault(); event.stopPropagation();
      ask(() => target.click());
    },
    discard() {
      const go = pending;
      host.question(false);
      host.close();
      if (go) queueMicrotask(go);
    }
  };
}
