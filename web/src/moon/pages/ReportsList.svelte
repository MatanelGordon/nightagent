<script lang="ts">
  // The Reports tab of History in Moon mode: the steps whose report is ready, newest first, each linking to the real report page.
  import { onMount } from 'svelte';
  import { displayZone } from '../../lib/format';
  import { readRuns } from '../../lib/page-reads';
  import { reportHash } from '../../lib/router';
  import Button from '../../lib/ui/Button.svelte';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import { formatInstant, isTime, type Fetcher, type Run } from '../../lib/timeline/run-data';

  export let fetcher: Fetcher | undefined = undefined;

  type Entry = { run: string; step: string; at: string; key: string };

  let entries: Entry[] = [];
  let cursor: string | null = '';
  let loading = true;
  let loadingMore = false;
  let error = '';
  let moreError = '';
  let alive = true;

  const when = (step: { report_at?: string; finished: string; started: string }) =>
    [step.report_at, step.finished, step.started].find((value) => isTime(value)) ?? '';

  function collect(runs: Run[]): Entry[] {
    return runs.flatMap((run) => run.steps
      .filter((step) => step.report === 'ready')
      .map((step) => ({ run: run.id, step: step.name, at: when(step), key: `${run.id}/${step.name}` })));
  }

  function merge(found: Entry[]) {
    const known = new Set(entries.map((entry) => entry.key));
    entries = [...entries, ...found.filter((entry) => !known.has(entry.key))]
      .sort((a, b) => (Date.parse(b.at) || 0) - (Date.parse(a.at) || 0));
  }

  async function load() {
    loading = true;
    error = '';
    try {
      const result = await readRuns('', fetcher);
      if (!alive) return;
      entries = [];
      merge(collect(result.items));
      cursor = result.next_cursor;
    } catch {
      if (alive) error = 'Reports could not be loaded. Try again or check the Activity page.';
    }
    if (alive) loading = false;
  }

  async function more() {
    if (!cursor || loadingMore) return;
    loadingMore = true;
    moreError = '';
    try {
      const result = await readRuns(cursor, fetcher);
      if (!alive) return;
      merge(collect(result.items));
      cursor = result.next_cursor;
    } catch {
      if (alive) moreError = 'More reports could not be loaded. Try again or check the Activity page.';
    }
    if (alive) loadingMore = false;
  }

  onMount(() => {
    void load();
    return () => { alive = false; };
  });
</script>

<h1 class="sr-only">Reports</h1>
{#if loading}
  <Empty title="Loading reports" state="loading" />
{:else if error}
  <Notice class="mt-4" action="Try again" onclick={load}><p>{error}</p></Notice>
{:else if !entries.length && !cursor}
  <Empty title="No reports yet" description="A report appears here when a step finishes and its report is ready."><a class="btn-quiet mt-3" href="#runs">Open Runs</a></Empty>
{:else}
  <ul class="mt-4 divide-y divide-line rounded-panel border border-line" aria-label="Reports">
    {#each entries as entry (entry.key)}
      <li>
        <a class="entry flex min-h-11 flex-col gap-0.5 px-4 py-2" href={reportHash(entry.run, entry.step)} aria-label={`Report of ${entry.step}, run ${entry.run}`}>
          <span class="truncate font-mono link">{entry.step}</span>
          <span class="flex min-w-0 flex-wrap gap-x-2 text-xs text-faint [overflow-wrap:anywhere]"><span class="font-mono">{entry.run}</span>{#if entry.at}<span>{formatInstant(entry.at, { timeZone: $displayZone })}</span>{/if}</span>
        </a>
      </li>
    {/each}
  </ul>
  {#if moreError}<Notice class="mt-3" action="Try again" onclick={more}><p>{moreError}</p></Notice>{/if}
  <div class="mt-3 flex items-center justify-between gap-3">
    <p class="text-xs text-faint">Showing {entries.length} {entries.length === 1 ? 'report' : 'reports'}</p>
    {#if cursor}<Button label={loadingMore ? 'Loading…' : 'Show more'} variant="quiet" disabled={loadingMore} onclick={more}><Icon name="chevron" /></Button>{/if}
  </div>
{/if}

<style>
  /* Tailwind does not scan src/moon, so a utility that no classic page uses would have no rule. The page is already ink-900. */
  .entry:hover, .entry:focus-visible { background: var(--color-ink-800); }
</style>
