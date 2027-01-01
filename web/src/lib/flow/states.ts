import { words } from '../words';
import type { FlowState } from './types';

// laneWait are the words of a step that is ready while as many steps work as may work at once. help is its hover text.
export const laneWait = {
  text: 'Waiting for a free lane',
  help: 'It is ready. Prompts at once (Settings, Harness) are all in use.'
} as const;
// laneWords are those words for the Status of a step that waits for a lane, and nothing for any other step.
export const laneWords = (step: { status: string; waits_for?: 'lane' }): { label?: string; help?: string } =>
  step.status === 'queued' && step.waits_for === 'lane' ? { label: laneWait.text, help: laneWait.help } : {};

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
