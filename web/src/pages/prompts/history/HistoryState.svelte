<script lang="ts">
  const states: Record<string, { word: string; dot: string }> = {
    running: { word: 'Running', dot: 'bg-info animate-pulse' },
    queued: { word: 'Queued', dot: 'border border-faint' },
    waiting: { word: 'Waiting', dot: 'bg-warn' },
    waiting_for_budget: { word: 'Waiting for budget', dot: 'bg-warn' },
    done: { word: 'Done', dot: 'bg-ok' },
    failed: { word: 'Failed', dot: 'bg-bad' },
    skipped: { word: 'Skipped', dot: 'bg-faint' },
    not_started: { word: 'Not started', dot: 'bg-faint' },
    canceled: { word: 'Canceled', dot: 'bg-muted' }
  };

  export let state: string;
  $: shown = states[state] || { word: state || 'Unknown', dot: 'bg-faint' };
</script>

<span class="st"><i class={`dot ${shown.dot}`} aria-hidden="true"></i>{shown.word}</span>
