// The words of the setting "Last run must succeed": one place, so that the arrow, the switch and the cards agree.
export const requiresWords = {
  // name: the accessible name of the switch. helper: the line beside it.
  name: 'Last run must succeed',
  helper: 'On: skipped if the step before it fails. Off: it runs anyway.',
  // tooltip: the hover text and the accessible name of the arrow, and the plain text on a step of a run.
  tooltip: 'Runs only if the previous step succeeded',
  // check and badge: the mark and the words on the arrow and on the chip of a card.
  check: '✓',
  badge: '✓ must succeed',
  legendPlain: 'Thin arrow: runs when the previous step ends, also after a failure',
  legendRequires: 'Thick arrow with ✓: runs only if the previous step succeeded',
  // changed: the notice after the queue changed under the switch. Nothing that was typed is kept there, so it
  // does not use the sentence of the forms.
  changed: 'The queue changed meanwhile. The switch shows what is stored; try again.'
};

// Why a prompt of the queue is held by a step, as NightAgent's reason code says it (docs/API.md). The words are
// those of the note that a skipped step of a run carries.
const reasons: Record<string, string> = {
  parent_failed: 'Skipped: the previous step failed',
  parent_canceled: 'Skipped: the previous step was canceled',
  parent_skipped: 'Skipped: the previous step was skipped'
};
export const skipReason = (code: string | undefined): string | undefined => code ? reasons[code] : undefined;

// skipNote is the note of a skipped step of a run, when it says why the step was skipped.
export const skipNote = (note: string | undefined): string | undefined => note?.startsWith('Skipped: ') ? note : undefined;
