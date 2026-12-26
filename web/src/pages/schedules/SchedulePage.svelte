<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import Table from '../../lib/ui/Table.svelte';
  import { onMount } from 'svelte';
  import { APIError, requestJSON } from '../../lib/api';
  import { instant, nightly } from '../../lib/format';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Empty from '../../lib/ui/Empty.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { readSchedule, scheduleIDFromHash, uiState, type ScheduleDefinition, type ScheduleHistory, type ScheduleSummary } from './api';

  export let title = 'Schedule';
  const pageActive = resolveLoadsOnDestroy('schedule');
  const id = scheduleIDFromHash();
  let definition: ScheduleDefinition | null = null;
  let status: ScheduleSummary | null = null;
  let history: ScheduleHistory[] = [];
  let etag = '';
  let loading = true;
  let error = '';
  let confirmOpen = false;
  let wantedEnabled: boolean | null = null;
  let saving = false;

  async function load() {
    const hasContent = definition !== null && status !== null;
    if (!hasContent) loading = true;
    try {
      const [saved, live, runs] = await Promise.all([
        readSchedule(id),
        requestJSON<ScheduleSummary>(`schedules/${encodeURIComponent(id)}/status`),
        requestJSON<{ items: ScheduleHistory[] }>(`schedules/${encodeURIComponent(id)}/runs`)
      ]);
      if (!pageActive()) return;
      definition = saved.definition;
      etag = saved.etag;
      status = live;
      history = runs.items;
      error = '';
      resolve('load:schedule');
    } catch (reason) {
      if (!pageActive()) return;
      if (hasContent) notify({ tone: 'error', text: 'The schedule could not be updated. Try again or check the Logs page.', key: 'load:schedule' });
      else error = reason instanceof Error ? reason.message : String(reason);
    }
    finally { if (pageActive()) loading = false; }
  }

  function openToggle() {
    if (!definition?.settings) return;
    wantedEnabled = !definition.settings.enabled;
    confirmOpen = true;
  }

  function closeToggle() {
    confirmOpen = false;
    wantedEnabled = null;
  }

  async function toggle() {
    if (!definition?.settings || wantedEnabled === null) return;
    saving = true;
    try {
      const changed = { ...definition, settings: { ...definition.settings, enabled: wantedEnabled } };
      await requestJSON(`schedules/${encodeURIComponent(id)}`, { method: 'PUT', body: changed, etag });
      resolve(`toggle-schedule:${id}`);
      closeToggle();
      await load();
    } catch (reason) {
      notify({ tone: 'error', text: 'The schedule could not be changed. Try again or check the Logs page.', detail: actionErrorDetail(reason), key: `toggle-schedule:${id}` });
      if (reason instanceof APIError && reason.code === 'revision_changed') {
        try {
          const current = await readSchedule(id);
          definition = current.definition;
          etag = current.etag;
        } catch (refreshReason) {
          notify({ tone: 'error', text: 'The schedule could not be changed. Try again or check the Logs page.', detail: actionErrorDetail(refreshReason) ?? actionErrorDetail(reason), key: `toggle-schedule:${id}` });
        }
      }
    }
    finally { saving = false; }
  }

  onMount(load);
</script>

<section data-route="schedule" aria-label={title} class="min-w-0 overflow-x-hidden">
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading schedule…</p>
  {:else if error}<div class="rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><div class="mt-4 flex gap-2"><button class="btn" type="button" on:click={load}>Try again</button><a class="btn" href="#schedules">Back to schedules</a></div></div>
  {:else if definition && status}
    <header class="flex flex-wrap items-start gap-3"><div class="min-w-0 flex-1"><h1 class="text-xl font-semibold">{status.name}</h1><p class="font-mono text-xs text-faint">{id}</p><p class="mt-2 text-muted">{status.summary} · {status.timezone}</p></div><a class="btn" href={`#schedules/${encodeURIComponent(id)}/edit`}>{status.issue ? 'Fix' : 'Edit'}</a>{#if definition.settings}<button class="btn-primary" type="button" on:click={openToggle}>{definition.settings.enabled ? 'Disable' : 'Enable'}</button>{/if}</header>
    {#if status.issue}<p class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3 text-bad" role="alert">{status.issue.error}</p>{/if}
    <section class="panel mt-5 p-4" aria-label="Schedule status"><dl class="kv"><dt>State</dt><dd><Status state={uiState(status.state)} /></dd><dt>Next due</dt><dd>{nightly(status.next_at, { timeZone: status.timezone }) || '—'}</dd><dt>Last run</dt><dd>{status.last_run ? instant(status.last_run.started, { timeZone: status.timezone }) : 'No runs yet'}</dd></dl></section>
    <div class="mt-5 grid gap-4 desk:grid-cols-2"><section class="panel min-w-0 p-4" aria-labelledby="schedule-prompt-title"><h2 id="schedule-prompt-title" class="font-semibold">prompt.md</h2><pre class="mt-3 max-h-96 overflow-auto whitespace-pre-wrap rounded-ctl bg-ink-950 p-3 font-mono text-xs">{definition.prompt || 'Missing or unreadable.'}</pre></section><section class="panel min-w-0 p-4" aria-labelledby="schedule-settings-title"><h2 id="schedule-settings-title" class="font-semibold">settings.json</h2><pre class="mt-3 max-h-96 overflow-auto whitespace-pre-wrap rounded-ctl bg-ink-950 p-3 font-mono text-xs">{definition.settings ? JSON.stringify(definition.settings, null, 2) : definition.raw_settings || 'Missing or unreadable.'}</pre></section></div>
    <section class="panel mt-5 p-4" aria-labelledby="schedule-history"><h2 id="schedule-history" class="font-semibold">History</h2><div class="mt-3"><Table label="History" columns={['Due', 'Started', 'Outcome', 'Links']} rows={history.map(entry => [nightly(entry.scheduled_for, { timeZone: entry.timezone }), instant(entry.started, { timeZone: entry.timezone }), entry.status, ''])}>
      <svelte:fragment slot="empty"><Empty title="No runs yet" description="This schedule has not started a run." /></svelte:fragment>
      <svelte:fragment slot="cell" let:cell let:column let:index>
        {#if column === 2}<Status state={uiState(history[index].status)} />
        {:else if column === 3}{@const entry = history[index]}<a class="text-link" href={`#run/${encodeURIComponent(entry.id)}`}>Run</a> · <a class="text-link" href={`#step/${encodeURIComponent(entry.id)}/${encodeURIComponent(entry.step)}`}>Log</a>{#if entry.report === 'ready'}{' · '}<a class="text-link" href={`#report/${encodeURIComponent(entry.id)}/${encodeURIComponent(entry.step)}`}>Report</a>{/if}
        {:else}{cell}{/if}
      </svelte:fragment>
    </Table></div></section>
  {/if}
  {#if confirmOpen && wantedEnabled !== null}<Dialog title={wantedEnabled ? 'Enable schedule' : 'Disable schedule'} confirm={wantedEnabled ? 'Enable' : 'Disable'} busy={saving} onclose={closeToggle} onconfirm={toggle}><p class="mt-2 text-muted">{wantedEnabled ? 'The next occurrence will be calculated before enabling.' : 'Future runs will stop. An active run can finish.'}</p></Dialog>{/if}
</section>
