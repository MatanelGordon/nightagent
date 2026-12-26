import { words } from '../words';
import type { FlowState } from './types';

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
