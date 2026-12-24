<script lang="ts">
  type TimelineEvent = {
    at: string;
    status: 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'canceled' | string;
    title: string;
    note?: string;
  };
  export let label: string;
  export let events: TimelineEvent[] = [];

  const clock = (value: string) => {
    const date = new Date(value);
    return Number.isNaN(date.valueOf()) ? '—' : new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(date);
  };
  const dot = (status: string) => ({
    running: 'bg-info', queued: 'border border-faint bg-ink-900', waiting: 'bg-warn', done: 'bg-ok', failed: 'bg-bad', skipped: 'bg-faint', canceled: 'bg-muted'
  })[status] ?? 'bg-faint';
</script>

{#if events.length === 0}
  <p class="py-6 text-muted" role="status">No events yet</p>
{:else}
  <ol class="ml-[3px] border-l border-line pl-4" aria-label={label}>
    {#each events as event, index (`${event.at}-${event.status}-${index}`)}
      <li class="relative pb-4 last:pb-0">
        <i class={`dot absolute left-[-19.5px] top-[6px] ring-4 ring-ink-900 ${dot(event.status)}`} aria-hidden="true"></i>
        <div class="flex items-baseline justify-between gap-3">
          <span class="min-w-0 text-[12.5px] font-medium text-fg">{event.title}</span>
          <time class="flex-none font-mono text-[11.5px] text-faint" datetime={event.at}>{clock(event.at)}</time>
        </div>
        {#if event.note}<p class="mt-0.5 text-[12px] text-muted">{event.note}</p>{/if}
      </li>
    {/each}
  </ol>
{/if}
