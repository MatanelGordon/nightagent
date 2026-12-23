<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import Empty from '../../lib/ui/Empty.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { formatTime, readSchedule, scheduleIDFromHash, uiState, type ScheduleDefinition, type ScheduleHistory, type ScheduleSummary } from './api';

  export let title = 'Schedule';
  const id = scheduleIDFromHash();
  let definition: ScheduleDefinition | null = null;
  let status: ScheduleSummary | null = null;
  let history: ScheduleHistory[] = [];
  let etag = '';
  let loading = true;
  let error = '';
  let confirmOpen = false;
  let saving = false;

  async function load() {
    loading = true;
    try {
      const listed = await requestJSON<{ items: ScheduleSummary[] }>(`schedules?q=${encodeURIComponent(id)}&limit=1`);
      if (!listed.items.some((item) => item.id === id)) throw new Error('Schedule not found.');
      const [saved, live, runs] = await Promise.all([
        readSchedule(id),
        requestJSON<ScheduleSummary>(`schedules/${encodeURIComponent(id)}/status`),
        requestJSON<{ items: ScheduleHistory[] }>(`schedules/${encodeURIComponent(id)}/runs`)
      ]);
      definition = saved.definition;
      etag = saved.etag;
      status = live;
      history = runs.items;
      error = '';
    } catch (reason) { error = reason instanceof Error ? reason.message : String(reason); }
    finally { loading = false; }
  }

  async function toggle() {
    if (!definition?.settings) return;
    saving = true;
    try {
      definition.settings.enabled = !definition.settings.enabled;
      await requestJSON(`schedules/${encodeURIComponent(id)}`, { method: 'PUT', body: definition, etag });
      confirmOpen = false;
      await load();
    } catch (reason) { error = reason instanceof Error ? reason.message : String(reason); }
    finally { saving = false; }
  }

  onMount(load);
</script>

<section data-route="schedule" aria-label={title} class="min-w-0 overflow-x-hidden px-4 py-5 [&_button]:min-h-11 tab:px-6 tab:py-6 tab:[&_button]:min-h-8">
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading schedule…</p>
  {:else if error}<div><p class="rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{error}</p><a class="btn mt-4" href="#schedules">Back to schedules</a></div>
  {:else if definition && status}
    <header class="flex flex-wrap items-start gap-3"><div class="min-w-0 flex-1"><h1 class="text-[18px] font-semibold">{status.name}</h1><p class="font-mono text-[11px] text-faint">{id}</p><p class="mt-2 text-muted">{status.summary} · {status.timezone}</p></div><a class="btn" href={`#schedules/${encodeURIComponent(id)}/edit`}>{status.issue ? 'Fix' : 'Edit'}</a>{#if definition.settings}<button class="btn-primary" type="button" on:click={() => confirmOpen = true}>{definition.settings.enabled ? 'Disable' : 'Enable'}</button>{/if}</header>
    {#if status.issue}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{status.issue.error}</p>{/if}
    <section class="panel mt-5 p-4" aria-label="Schedule status"><dl class="kv"><dt>State</dt><dd><Status state={uiState(status.state)} /></dd><dt>Next due</dt><dd>{formatTime(status.next_at, status.timezone)}</dd><dt>Last run</dt><dd>{status.last_run ? formatTime(status.last_run.started) : 'No runs yet'}</dd></dl></section>
    <div class="mt-5 grid gap-4 desk:grid-cols-2"><section class="panel min-w-0 p-4" aria-labelledby="schedule-prompt-title"><h2 id="schedule-prompt-title" class="font-semibold">prompt.md</h2><pre class="mt-3 max-h-96 overflow-auto whitespace-pre-wrap rounded-ctl bg-ink-950 p-3 font-mono text-[12px]">{definition.prompt || 'Missing or unreadable.'}</pre></section><section class="panel min-w-0 p-4" aria-labelledby="schedule-settings-title"><h2 id="schedule-settings-title" class="font-semibold">settings.json</h2><pre class="mt-3 max-h-96 overflow-auto whitespace-pre-wrap rounded-ctl bg-ink-950 p-3 font-mono text-[12px]">{definition.settings ? JSON.stringify(definition.settings, null, 2) : definition.raw_settings || 'Missing or unreadable.'}</pre></section></div>
    <section class="panel mt-5 p-4" aria-labelledby="schedule-history"><h2 id="schedule-history" class="font-semibold">History</h2>{#if history.length === 0}<Empty title="No runs yet" description="This schedule has not started a run." />{:else}<div class="mt-3 max-w-[calc(100vw-96px)] overflow-x-auto tab:max-w-full"><table class="tbl min-w-[560px]"><thead><tr><th>Due</th><th>Started</th><th>Outcome</th><th>Links</th></tr></thead><tbody>{#each history as entry}<tr><td>{formatTime(entry.scheduled_for, entry.timezone)}</td><td>{formatTime(entry.started, entry.timezone)}</td><td><Status state={uiState(entry.status)} /></td><td><a href={`#run/${encodeURIComponent(entry.id)}`}>Run</a> · <a href={`#step/${encodeURIComponent(entry.id)}/${encodeURIComponent(entry.step)}`}>Log</a>{#if entry.report === 'ready'} · <a href={`#report/${encodeURIComponent(entry.id)}/${encodeURIComponent(entry.step)}`}>Report</a>{/if}</td></tr>{/each}</tbody></table></div>{/if}</section>
  {/if}
  {#if confirmOpen && definition?.settings}<div class="fixed inset-0 z-40 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="detail-toggle-title"><h2 id="detail-toggle-title" class="font-semibold">{definition.settings.enabled ? 'Disable schedule' : 'Enable schedule'}</h2><p class="mt-2 text-muted">{definition.settings.enabled ? 'Future runs will stop. An active run can finish.' : 'The next occurrence will be calculated before enabling.'}</p><div class="mt-4 flex justify-end gap-2"><button class="btn" type="button" on:click={() => confirmOpen = false}>Cancel</button><button class="btn-primary" type="button" disabled={saving} on:click={toggle}>{definition.settings.enabled ? 'Disable' : 'Enable'}</button></div></div></div>{/if}
</section>
