<script lang="ts">
  type State = 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'canceled';
  const states: Record<State, { word: string; dot: string }> = {
    running: { word: 'Running', dot: 'bg-info animate-pulse' },
    queued: { word: 'Queued', dot: 'border border-faint' },
    waiting: { word: 'Waiting', dot: 'bg-warn' },
    done: { word: 'Done', dot: 'bg-ok' },
    failed: { word: 'Failed', dot: 'bg-bad' },
    skipped: { word: 'Skipped', dot: 'bg-faint' },
    canceled: { word: 'Canceled', dot: 'bg-muted' }
  };

  export let state: State;
  export let detail = '';
  export let live: 'off' | 'polite' | 'assertive' = 'polite';
</script>

<span class="st" role="status" aria-live={live}>
  <i class={`dot ${states[state].dot}`} aria-hidden="true"></i>
  {states[state].word}{#if detail}{' · '}{detail}{/if}
</span>
