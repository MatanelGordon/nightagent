<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { nightly, relative } from '../../lib/format';
  import { actionErrorDetail, notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Empty from '../../lib/ui/Empty.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import SearchField from '../../lib/ui/SearchField.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import { readSchedule, uiState, type ScheduleList, type ScheduleSummary } from './api';

  export let title = 'Schedules';
  const pageActive = resolveLoadsOnDestroy('schedules');
  let data: ScheduleList | null = null;
  let loading = true;
  let error = '';
  let q = '';
  let state = '';
  let type = '';
  let confirm: ScheduleSummary | null = null;
  let wantedEnabled: boolean | null = null;
  let saving = false;
  let poll: ReturnType<typeof setInterval> | undefined;

  async function load(background = false) {
    if (!background) loading = true;
    try {
      const params = new URLSearchParams({ q, state, type, limit: '50' });
      const next = await requestJSON<ScheduleList>(`schedules?${params}`);
      if (!pageActive()) return;
      data = next;
      error = '';
      resolve('load:schedules');
    } catch (reason) {
      if (!pageActive()) return;
      if (data) notify({ tone: 'error', text: 'Schedules could not be updated. Try again or check the Logs page.', key: 'load:schedules' });
      else error = reason instanceof Error ? reason.message : String(reason);
    } finally { if (pageActive()) loading = false; }
  }

  function openToggle(item: ScheduleSummary) {
    confirm = item;
    wantedEnabled = !item.enabled;
  }

  function closeToggle() {
    confirm = null;
    wantedEnabled = null;
  }

  async function toggle() {
    if (!confirm || wantedEnabled === null) return;
    const item = confirm;
    saving = true;
    try {
      const { definition, etag } = await readSchedule(item.id);
      if (!definition.settings) throw new Error('This schedule has invalid settings and must be repaired first.');
      const changed = { ...definition, settings: { ...definition.settings, enabled: wantedEnabled } };
      await requestJSON(`schedules/${encodeURIComponent(item.id)}`, { method: 'PUT', body: changed, etag });
      resolve(`toggle-schedule:${item.id}`);
      closeToggle();
      await load(true);
    } catch (reason) {
      notify({ tone: 'error', text: 'The schedule could not be changed. Try again or check the Logs page.', detail: actionErrorDetail(reason), key: `toggle-schedule:${item.id}` });
    }
    finally { saving = false; }
  }

  onMount(() => {
    load();
    poll = setInterval(() => load(true), 5000);
    return () => { if (poll) clearInterval(poll); };
  });
</script>

<svelte:window on:keydown={(event) => event.key === 'Escape' && closeToggle()} />
<section data-route="schedules" aria-label={title} class="min-w-0 overflow-x-hidden px-4 py-5 [&_input]:min-h-11 [&_select]:min-h-11 tab:px-6 tab:py-6 tab:[&_input]:min-h-8 tab:[&_select]:min-h-8">
  <h1 class="sr-only">{title}</h1>
  <div class="flex items-start justify-between gap-4">
    <p class="pt-1.5 text-[13px] text-muted">{data ? `${data.items.filter((item) => item.enabled).length} of ${data.items.length} enabled` : 'Recurring prompts'}</p>
    <a href="#schedules/new" class="btn-primary shrink-0"><Icon name="plus" />New schedule</a>
  </div>
  <div class="mt-4 grid grid-cols-2 gap-2 tab:flex" role="search" aria-label="Filter schedules">
    <SearchField class="col-span-2 tab:max-w-[420px] tab:flex-1" label="Search by name or ID" placeholder="Search by name or ID" bind:value={q} on:change={() => load()} />
    <label><span class="sr-only">State</span><select class="input tab:w-auto" bind:value={state} on:change={() => load()}><option value="">All states</option><option value="problem">Problems</option><option value="waiting">Waiting</option><option value="scheduled">Scheduled</option><option value="disabled">Disabled</option></select></label>
    <label><span class="sr-only">Rule type</span><select class="input tab:w-auto" bind:value={type} on:change={() => load()}><option value="">All rule types</option><option value="daily">Daily</option><option value="weekly">Weekly</option><option value="cron">Cron</option><option value="interval">Interval</option><option value="script">Script</option></select></label>
  </div>
  {#if loading}<p class="py-12 text-center text-muted" role="status">Loading schedules…</p>
  {:else if error && !data}<div class="mt-4 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={() => load()}>Try again</button></div>
  {:else if data && data.items.length === 0}<Empty title="No scheduled prompts yet" description="Create a schedule for a prompt that should run on its own timetable."><a class="btn-primary mt-4" href="#schedules/new">New schedule</a></Empty>
  {:else if data}
    {#if !data.capabilities.enabled}<p class="mt-4 rounded-panel border border-warn/40 bg-warn/10 px-4 py-3 text-warn" role="status">Automatic scheduling is off. Saved prompts will wait.</p>{/if}
    <ul class="mt-5 divide-y divide-line border-y border-line tab:hidden" aria-label="Schedules">
      {#each data.items as item (item.id)}
        <li class="relative py-3">
          <div class="flex min-w-0 items-start gap-3">
            <a class="min-w-0 flex-1 after:absolute after:inset-0" href={`#schedules/${encodeURIComponent(item.id)}`}><span class="block truncate font-medium">{item.name}</span><span class="block truncate font-mono text-[11px] text-faint">{item.id}</span></a>
            <button type="button" role="switch" aria-checked={item.enabled} aria-label={`${item.name} enabled`} class="group relative z-10 inline-grid h-11 w-11 shrink-0 place-items-center rounded-ctl" on:click={() => openToggle(item)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button>
          </div>
          <p class="mt-1 text-[12px] text-muted">{item.summary || '—'}{#if item.issue}<span class="ml-2 text-bad">{item.issue.error}</span>{/if}</p>
          <p class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px]"><span>{item.next_at ? relative(item.next_at) : item.state}</span><span class="font-mono text-faint">{nightly(item.next_at, { timeZone: item.timezone }) || '—'}</span>{#if item.last_run}<Status state={uiState(item.last_run.status)} />{:else}<span class="text-faint">No runs yet</span>{/if}</p>
        </li>
      {/each}
    </ul>
    <div class="mt-5 hidden overflow-x-auto tab:block">
      <table class="tbl min-w-[620px]" aria-label="Schedules">
        <thead><tr><th>Name</th><th>Rule</th><th>Next due</th><th>Last run</th><th class="text-center">On</th></tr></thead>
        <tbody>{#each data.items as item (item.id)}<tr>
          <td class="relative py-2"><a class="font-medium after:absolute after:inset-0" href={`#schedules/${encodeURIComponent(item.id)}`}>{item.name}</a><span class="ml-2 font-mono text-[11px] text-faint">{item.id}</span></td>
          <td class="py-2 text-muted">{item.summary || '—'}{#if item.issue}<span class="mt-1 block text-[12px] text-bad">{item.issue.error}</span>{/if}</td>
          <td class="py-2"><span class:item-state-bad={item.issue}>{item.next_at ? relative(item.next_at) : item.state}</span><span class="block font-mono text-[11px] text-faint">{nightly(item.next_at, { timeZone: item.timezone }) || '—'}</span></td>
          <td class="py-2">{#if item.last_run}<a class="relative z-10" href={`#step/${encodeURIComponent(item.last_run.id)}/${encodeURIComponent(item.last_run.step)}`}><Status state={uiState(item.last_run.status)} /></a>{:else}<span class="text-faint">No runs yet</span>{/if}</td>
          <td class="py-2 text-center"><button type="button" role="switch" aria-checked={item.enabled} aria-label={`${item.name} enabled`} class="group relative z-10 inline-grid h-11 w-11 place-items-center rounded-ctl" on:click={() => openToggle(item)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button><span class="sr-only">{uiState(item.state)}</span></td>
        </tr>{/each}</tbody>
      </table>
    </div>
    {#if data.capabilities.scan_issues.length}<section class="panel mt-5 p-4" aria-labelledby="scan-issues"><h2 id="scan-issues" class="font-semibold">Entries that need attention</h2>{#each data.capabilities.scan_issues as issue}<p class="mt-2"><span class="font-mono">{issue.entry}</span> · <span class="text-bad">{issue.issue.error}</span></p>{/each}</section>{/if}
  {/if}

  {#if confirm && wantedEnabled !== null}<div class="fixed inset-0 z-40 grid place-items-center bg-black/60 p-4"><div class="float w-full max-w-[420px] p-4" role="alertdialog" aria-modal="true" aria-labelledby="toggle-title"><h2 id="toggle-title" class="text-[15px] font-semibold">{wantedEnabled ? 'Enable schedule' : 'Disable schedule'}</h2><p class="mt-2 text-muted">{wantedEnabled ? 'The next occurrence will be calculated before this schedule is enabled.' : 'Future runs will stop. An active run can finish.'}</p><div class="mt-4 flex justify-end gap-2"><button class="btn" type="button" on:click={closeToggle}>Cancel</button><button class="btn-primary" type="button" disabled={saving} on:click={toggle}>{wantedEnabled ? 'Enable' : 'Disable'}</button></div></div></div>{/if}
</section>
