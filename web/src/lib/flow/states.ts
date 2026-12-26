import type { FlowState } from './types';

// The one word and the one dot of each state, wherever a step, a prompt or a run shows it.
export const flowStates: Record<FlowState, { word: string; dot: string }> = {
  running: { word: 'Running', dot: 'bg-info animate-pulse' },
  queued: { word: 'Ahead', dot: 'border border-faint' },
  waiting: { word: 'Waiting', dot: 'bg-warn' },
  done: { word: 'Done', dot: 'bg-ok' },
  failed: { word: 'Failed', dot: 'bg-bad' },
  skipped: { word: 'Skipped', dot: 'bg-faint' },
  moved: { word: 'Went on in the chain', dot: 'bg-faint' },
  canceled: { word: 'Canceled', dot: 'bg-muted' }
};
