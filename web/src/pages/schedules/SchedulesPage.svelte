<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { onMount } from 'svelte';
  import { requestJSON } from '../../lib/api';
  import { nightly, relative } from '../../lib/format';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import Empty from '../../lib/ui/Empty.svelte';
  import Notice from '../../lib/ui/Notice.svelte';
  import SearchField from '../../lib/ui/SearchField.svelte';
  import Status from '../../lib/ui/Status.svelte';
  import Switch from '../../lib/ui/Switch.svelte';
  import ScheduleProjectCell from './ScheduleProjectCell.svelte';
  import When from './when/When.svelte';
  import { describeWhen } from './when/describe';
  import { listAllSchedules, readSchedule, toggleProblem, uiState, type ScheduleList, type ScheduleSummary } from './api';

  export let title = 'Schedules';
  const pageActive = resolveLoadsOnDestroy('schedules');
  let data: ScheduleList | null = null;
  let loading = true;
  let error = '';
  let q = '';
  let state = '';
  const states = [{ value: '', label: 'All' }, { value: 'problem', label: 'Problems' }, { value: 'waiting', label: 'Waiting' }, { value: 'scheduled', label: 'Scheduled' }, { value: 'disabled', label: 'Disabled' }];
  let type = '';
  let confirm: ScheduleSummary | null = null;
  let wantedEnabled: boolean | null = null;
  let saving = false;
  let toggleError = '';
  let poll: ReturnType<typeof setInterval> | undefined;
  // No schedule at all: the page is then one invitation, without a count or filters.
  // It follows the filters that gave data, not what is being typed.
  let applied = false;
  // The column is there only when a schedule has a project, so that the page stays as it was without projects.
  $: projects = !!data?.items.some((item) => item.project);
  $: issue = data?.capabilities?.issue;
  $: first = !applied && !!data && data.items.length === 0;

  // Reading all pages takes time. Only an answer for the filters that were asked for last is shown, and not
  // over a newer one. A poll asks for the same filters again: what is being typed is not asked for yet.
  let filters = { q, state, type };
  let question = JSON.stringify(filters);
  let answered = '';
  let asking = 0;
  let shown = 0;
  let polling = false;
  const whenOf = (item: ScheduleSummary, zone: string) => describeWhen(item, { serviceZone: zone, at: item.next_at || undefined });
  const errorId = (kind: string, index: number) => `schedule-error-${kind}-${index}`;

  async function load(background = false) {
    if (!background) {
      loading = true;
      filters = { q, state, type };
      question = JSON.stringify(filters);
    }
    const mine = ++asking;
    const key = question;
    const asked = !!(filters.q || filters.state || filters.type);
    let ended = true;
    const outdated = () => !pageActive() || key !== question || mine < shown;
    try {
      const next = await listAllSchedules(filters);
      if (outdated()) return;
      shown = mine;
      data = next;
      answered = key;
      applied = asked;
      error = '';
      resolve('load:schedules');
    } catch (reason) {
      // A poll that fails leaves the answer to the reading the person waits for.
      if (outdated() || (background && loading)) { ended = false; return; }
      // The list on the page stays only when it is the one of these filters.
      if (data && key === answered) { error = ''; notify({ tone: 'error', text: 'Schedules could not be updated. Try again or check the Activity page.', key: 'load:schedules' }); }
      else error = reason instanceof Error ? reason.message : String(reason);
    } finally { if (ended && pageActive() && key === question) loading = false; }
  }

  async function pollList() {
    if (polling) return;
    polling = true;
    await load(true);
    polling = false;
  }

  function openToggle(item: ScheduleSummary) {
    confirm = item;
    wantedEnabled = !item.enabled;
  }

  function closeToggle() {
    confirm = null;
    wantedEnabled = null;
    toggleError = '';
  }

  async function toggle() {
    if (!confirm || wantedEnabled === null) return;
    const item = confirm;
    saving = true;
    toggleError = '';
    try {
      const { definition, etag } = await readSchedule(item.id);
      if (!definition.settings) { toggleError = 'This schedule has invalid settings and must be repaired first.'; return; }
      const changed = { ...definition, settings: { ...definition.settings, enabled: wantedEnabled } };
      await requestJSON(`schedules/${encodeURIComponent(item.id)}`, { method: 'PUT', body: changed, etag });
      closeToggle();
      await load(true);
    } catch (reason) { toggleError = toggleProblem(reason); }
    finally { saving = false; }
  }

  onMount(() => {
    load();
    poll = setInterval(pollList, 5000);
    return () => { if (poll) clearInterval(poll); };
  });
</script>

<section data-route="schedules" aria-label={title} class="min-w-0 overflow-x-hidden">
  <h1 class="sr-only">{title}</h1>
  {#if data && !first}
    <p class="text-sm text-muted">{#if error}The count could not be read.{:else}{data.items.filter((item) => item.enabled).length} of {data.items.length} enabled{/if}</p>
    <div class="mt-4 grid grid-cols-2 gap-2 tab:flex tab:flex-wrap tab:items-center" role="search" aria-label="Filter schedules">
      <SearchField class="col-span-2 tab:max-w-[420px] tab:flex-1" label="Search by name or ID" placeholder="Search by name or ID" bind:value={q} on:change={() => load()} />
      <!-- Five choices or fewer that exclude each other are chips; a longer list is a select. -->
      <div class="col-span-2 flex flex-wrap items-center gap-1.5" role="group" aria-label="State">
        {#each states as choice (choice.value)}<button type="button" class="chip" aria-pressed={state === choice.value} on:click={() => { state = choice.value; void load(); }}>{choice.label}</button>{/each}
      </div>
      <label class="col-span-2"><span class="sr-only">Rule type</span><select class="input tab:w-auto" bind:value={type} on:change={() => load()}><option value="">All rule types</option><option value="daily">Daily</option><option value="weekly">Weekly</option><option value="cron">Cron</option><option value="interval">Interval</option><option value="script">Script</option></select></label>
    </div>
  {/if}
  {#if loading}<Empty title="Loading schedules…" state="loading" />
  {:else if error}<Notice class="mt-4" action="Try again" onclick={() => load()}><p>{error}</p></Notice>
  {:else if first && issue}<Notice class="mt-4"><p>{issue.error}</p></Notice><a class="btn mt-4" href="#schedules/new">New schedule</a>
  {:else if first}<Empty title="No schedules yet" description="A schedule runs a prompt on its own timetable."><a class="btn mt-4" href="#schedules/new">New schedule</a></Empty>
  {:else if data && data.items.length === 0}{#if issue}<Notice class="mt-4"><p>{issue.error}</p></Notice>{/if}<Empty title="No schedule matches" />
  {:else if data}
    {#if issue}<Notice class="mt-4"><p>{issue.error}</p></Notice>{/if}
    {#if !data.capabilities.enabled}<p class="mt-4 rounded-panel border border-warn/40 bg-warn/10 px-4 py-3 text-warn" role="status">Automatic scheduling is off. Saved prompts will wait.</p>{/if}
    <div class="@container mt-5 min-w-0">
    <ul class="divide-y divide-line border-y border-line @min-[800px]:hidden" aria-label="Schedules">
      {#each data.items as item, index (item.id)}
        {@const view = whenOf(item, data.capabilities.service_timezone)}
        {@const note = view.error ? errorId('card', index) : undefined}
        <li class="relative py-3">
          <div class="flex min-w-0 items-start gap-3">
            <a class="min-h-11 min-w-0 flex-1 after:absolute after:inset-0" href={`#schedules/${encodeURIComponent(item.id)}`} title={item.name} aria-describedby={note}><span class="link block truncate font-medium">{item.name}</span><span class="block truncate font-mono text-xs text-faint">{item.id}</span></a>
            <Switch class="relative z-10" label={`${item.name} enabled`} checked={item.enabled} onchange={() => openToggle(item)} aria-describedby={note} />
          </div>
          <div class="mt-1"><When {view} zone={item.timezone} errorId={note} /></div>
          {#if projects && item.project}<p class="mt-1 min-w-0 text-xs"><ScheduleProjectCell project={item.project} label /></p>{/if}
          <p class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs"><span>{item.next_at ? relative(item.next_at) : item.state}</span><span class="font-mono text-faint">{nightly(item.next_at, { timeZone: item.timezone }) || '—'}</span>{#if item.last_run}<Status state={uiState(item.last_run.status)} />{:else}<span class="text-faint">No runs yet</span>{/if}</p>
        </li>
      {/each}
    </ul>
    <div class="hidden @min-[800px]:block">
      <table class="tbl w-full table-fixed" aria-label="Schedules">
        <colgroup>{#if projects}<col class="w-[20%]" /><col class="w-[27%]" /><col class="w-[14%]" /><col class="w-[14%]" /><col class="w-[14%]" /><col class="w-[11%]" />{:else}<col class="w-[22%]" /><col class="w-[32%]" /><col class="w-[17%]" /><col class="w-[15%]" /><col class="w-[14%]" />{/if}</colgroup>
        <thead><tr><th>Name</th><th>When</th>{#if projects}<th>Project</th>{/if}<th>Next due</th><th>Last run</th><th class="text-center">On</th></tr></thead>
        <tbody>{#each data.items as item, index (item.id)}
          {@const view = whenOf(item, data.capabilities.service_timezone)}
          {@const note = view.error ? errorId('table', index) : undefined}
          <tr>
          <td class="relative max-w-0 py-2"><a class="link block truncate font-medium after:absolute after:inset-0" href={`#schedules/${encodeURIComponent(item.id)}`} title={item.name} aria-describedby={note}>{item.name}</a><span class="block truncate font-mono text-xs text-faint">{item.id}</span></td>
          <td class="max-w-0 py-2 align-top"><When {view} compact zone={item.timezone} errorId={note} /></td>
          {#if projects}<td class="max-w-0 py-2 align-top"><ScheduleProjectCell project={item.project} /></td>{/if}
          <td class="py-2"><span class:item-state-bad={item.issue}>{item.next_at ? relative(item.next_at) : item.state}</span><span class="block font-mono text-xs text-faint">{nightly(item.next_at, { timeZone: item.timezone }) || '—'}</span></td>
          <td class="py-2">{#if item.last_run}<a class="relative z-10" href={`#step/${encodeURIComponent(item.last_run.id)}/${encodeURIComponent(item.last_run.step)}`}><Status state={uiState(item.last_run.status)} /></a>{:else}<span class="text-faint">No runs yet</span>{/if}</td>
          <td class="py-2 text-center"><Switch class="relative z-10" label={`${item.name} enabled`} checked={item.enabled} onchange={() => openToggle(item)} aria-describedby={note} /><span class="sr-only">{uiState(item.state)}</span></td>
        </tr>{/each}</tbody>
      </table>
    </div>
    </div>
    {#if data.capabilities.scan_issues.length}<section class="panel mt-5 p-4" aria-labelledby="scan-issues"><h2 id="scan-issues" class="heading">Entries that need attention</h2>{#each data.capabilities.scan_issues as issue}<p class="mt-2"><span class="font-mono">{issue.entry}</span> · <span class="text-bad">{issue.issue.error}</span></p>{/each}</section>{/if}
  {/if}

  {#if confirm && wantedEnabled !== null}<Dialog title={wantedEnabled ? 'Enable schedule' : 'Disable schedule'} confirm={wantedEnabled ? 'Enable' : 'Disable'} busy={saving} error={toggleError} onclose={closeToggle} onconfirm={toggle}><p class="mt-2 text-muted">{wantedEnabled ? 'The next occurrence will be calculated before this schedule is enabled.' : 'Future runs will stop. An active run can finish.'}</p></Dialog>{/if}
</section>
