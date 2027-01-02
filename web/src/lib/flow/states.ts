import { words } from '../words';
import type { FlowState, StepBehind, WaitsFor } from './types';

// laneWait are the words of a step that is ready while as many steps work as may work at once. help is its hover text.
export const laneWait = {
  text: 'Waiting for a free lane',
  help: 'It is ready. Prompts at once (Settings, Harness) are all in use.'
} as const;
// folderWait are the words of a running step whose output folder does not answer.
export const folderWait = {
  text: 'Waiting for the folder',
  help: 'Its output folder does not answer. It goes on by itself when the disk or the network share is back.'
} as const;
// projectWait are the words of a step that waits because another step works in its folder, and the hover text. The
// hover text starts with the words, as a Flow node may cut them off.
const projectHelp = 'Another prompt works in the same folder. One prompt at a time works there (Settings, Projects).';
export const projectWait = (behind?: StepBehind): { text: string; help: string } => {
  const text = behind ? `Waits for ${behind.label} in ${behind.project}` : 'Waits for another prompt in the project';
  return { text, help: `${text}. ${projectHelp}` };
};
// wrap lets the pill wrap a long project name inside its card or cell, with the whole text on hover.
const wrap = { whole: true, class: 'max-w-full' } as const;
// laneWords are those words for the Status of a step that waits for a lane, for its folder or for its project, and
// nothing for any other step.
export const laneWords = (step: { status: string; waits_for?: WaitsFor; behind?: StepBehind }): { label?: string; help?: string; whole?: true; class?: string } => {
  if (step.status === 'queued' && step.waits_for === 'project') {
    const { text, help } = projectWait(step.behind);
    return { label: text, help, ...wrap };
  }
  return step.status === 'queued' && step.waits_for === 'lane' ? { label: laneWait.text, help: laneWait.help, ...wrap }
    : step.status === 'running' && step.waits_for === 'folder' ? { label: folderWait.text, help: folderWait.help, ...wrap } : {};
};
// The step behind may be a file name with spaces, and a project name has no limit on its words, so any words after
// "Waits for" are taken, except the usage limit ones.
const waitsForProject = /^Waits for (?!the usage limit).+ in ./;
// standingHelp is the hover text of a standing that is one of those words, and '' for any other.
export const standingHelp = (standing: string): string => {
  if (waitsForProject.test(standing) || standing === projectWait().text) return `${standing}. ${projectHelp}`;
  return [laneWait, folderWait].find((wait) => wait.text === standing)?.help ?? '';
};

export const flowStates: Record<FlowState, { word: string; dot: string; icon: string; pill: string }> = {
  running: { word: words.running, icon: 'play', pill: 'text-running bg-running/10', dot: 'bg-running animate-pulse' },
  queued: { word: words.queued, icon: 'clock', pill: 'text-muted bg-ink-700', dot: 'border border-faint' },
  waiting: { word: words.waiting, icon: 'pause', pill: 'text-warn bg-warn/10', dot: 'bg-warn' },
  done: { word: words.done, icon: 'check', pill: 'text-ok bg-ok/10', dot: 'bg-ok' },
  failed: { word: words.failed, icon: 'x', pill: 'text-bad bg-bad/10', dot: 'bg-bad' },
  skipped: { word: words.skipped, icon: 'arrow', pill: 'text-muted bg-ink-700', dot: 'bg-faint' },
  moved: { word: words.moved, icon: 'arrow', pill: 'text-muted bg-ink-700', dot: 'bg-faint' },
  canceled: { word: words.canceled, icon: 'stop', pill: 'text-muted bg-ink-700', dot: 'bg-muted' }
};
