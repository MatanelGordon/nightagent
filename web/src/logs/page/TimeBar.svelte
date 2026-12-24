<script lang="ts">
  import TimeZone from '../../lib/ui/TimeZone.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import type { LogRange } from '../engine';
  import { availableZones, timeOfWall, wallOf } from './time';

  export let value: LogRange;
  export let lastRun: { from: number; to: number | null } | undefined = undefined;
  export let onchange: (range: LogRange) => void = () => undefined;
  export let zones = availableZones();
  export let loading = false;
  export let onstop: () => void = () => undefined;

  const DAY = 86_400_000;
  const presetOf = (range: LogRange) => {
    if (range.preset) return range.preset;
    const to = Number(range.to);
    const from = Number(range.from);
    return Number.isFinite(to) && Math.abs(Date.now() - to) < 60_000 && Math.abs(to - from - DAY) < 60_000 ? 'day' : 'custom';
  };
  const timeKey = (input: LogRange['from']) => {
    if (input === null || input === undefined || input === '') return '';
    const numeric = input instanceof Date ? input.valueOf() : typeof input === 'number' ? input : Date.parse(input);
    return Number.isFinite(numeric) ? String(numeric) : String(input);
  };
  const rangeKey = (range: LogRange) => [
    timeKey(range.from), timeKey(range.to), range.preset || '', range.zone || '',
    Number(Boolean(range.app)), Number(Boolean(range.ui)), Number(Boolean(range.allSteps)),
    [...(range.steps || [])].sort().join('\n')
  ].join('\0');
  let preset = presetOf(value);
  let start = wallOf(value.from, value.zone || 'UTC');
  let end = wallOf(value.to, value.zone || 'UTC');
  let localSystem = Boolean(value.app);
  let localUI = Boolean(value.ui);
  let localAgent = Boolean(value.allSteps);
  let lastRange = rangeKey(value);
  let validation = '';

  $: zone = value.zone || Intl.DateTimeFormat().resolvedOptions().timeZone;
  $: if (rangeKey(value) !== lastRange) {
    lastRange = rangeKey(value);
    preset = presetOf(value);
    start = wallOf(value.from, zone);
    end = wallOf(value.to, zone);
    localSystem = Boolean(value.app);
    localUI = Boolean(value.ui);
    localAgent = Boolean(value.allSteps);
    validation = '';
  }
  $: system = localSystem;
  $: ui = localUI;
  $: agent = localAgent;
  $: selectedSources = Number(system) + Number(ui) + Number(agent);

  function emit(next: Partial<LogRange>) { onchange({ ...value, preset, ...next }); }

  function choosePreset(next: string) {
    preset = next;
    validation = '';
    if (next === 'custom') return;
    if (next === 'run' && lastRun) {
      emit({ ...lastRun, steps: [], preset: next });
      return;
    }
    const duration = next === 'quarter' ? 15 * 60_000 : next === 'hour' ? 3_600_000 : next === 'six-hours' ? 6 * 3_600_000 : next === 'week' ? 7 * DAY : DAY;
    const to = Date.now();
    emit({ from: to - duration, to: next === 'day' ? null : to, preset: next });
  }

  function typed() {
    const from = timeOfWall(start, zone);
    const to = end ? timeOfWall(end, zone) : null;
    validation = '';
    if (!Number.isFinite(from) || to !== null && !Number.isFinite(to)) { validation = 'Enter a valid start and end.'; return; }
    if (to !== null && from >= to) { validation = 'The start must be before the end.'; return; }
    if (from > Date.now() || to !== null && to > Date.now()) { validation = 'This range is in the future.'; return; }
    emit({ from, to, preset: 'custom' });
  }

  function source(name: 'system' | 'ui' | 'agent') {
    const current = name === 'system' ? system : name === 'ui' ? ui : agent;
    if (current && selectedSources === 1) return;
    if (name === 'system') localSystem = !system;
    else if (name === 'ui') localUI = !ui;
    else localAgent = !agent;
    emit({ app: localSystem, ui: localUI, allSteps: localAgent });
  }

  function setZone(next: string) {
    localStorage.setItem('nightagent.logs.zone', next);
    emit({ zone: next });
  }
</script>

<div data-area="range" class="grid w-full grid-cols-3 gap-px rounded-ctl border border-line-strong bg-line tab:grid-cols-[minmax(0,1fr)_auto] desk:w-auto desk:shrink-0 desk:flex" role="group" aria-label="Time range and sources">
  <label class="sr-only" for="logs-range">Range</label>
  <span class="relative col-span-3 min-w-44 tab:col-span-1">
    <Icon name="calendar" size="pointer-events-none absolute left-3 top-1/2 z-10 size-4 -translate-y-1/2 text-muted" />
    <select id="logs-range" data-log="preset" aria-label="Range" value={preset} on:change={(event) => choosePreset(event.currentTarget.value)} class="h-11 w-full appearance-none rounded-t-[5px] bg-ink-950 pl-9 pr-14 font-medium text-fg hover:bg-ink-800 tab:h-9 tab:rounded-l-[5px] tab:rounded-r-none">
      <option value="quarter">Last 15 minutes</option><option value="hour">Last hour</option><option value="six-hours">Last 6 hours</option><option value="day">Last 24 hours</option><option value="week">Last 7 days</option>{#if lastRun}<option value="run">Last run</option>{/if}<option value="custom">Custom…</option>
    </select>
    <span class="absolute right-1 top-1/2 z-20 -translate-y-1/2"><TimeZone id="tz-logs" mode="display" value={zone} {zones} onchange={setZone} /></span>
  </span>
  {#if preset === 'custom'}<div class="col-span-3 flex h-11 min-w-0 items-center gap-1.5 bg-ink-950 px-2 tab:col-span-2 tab:h-9 desk:order-last">
    <label class="sr-only" for="logs-start">Start</label>
    <input id="logs-start" data-log="from" aria-label="Start" aria-describedby="logs-range-said" aria-invalid={validation ? 'true' : undefined} type="datetime-local" bind:value={start} on:input={typed} class="h-7 min-w-0 flex-1 rounded bg-transparent px-1 font-mono text-[12px] text-fg hover:bg-ink-800 focus:bg-ink-800 tab:w-[132px] tab:flex-none" />
    <Icon name="arrow" size="size-3.5 text-faint" />
    <label class="sr-only" for="logs-end">End</label>
    <input id="logs-end" data-log="to" aria-label="End" aria-describedby="logs-range-said" aria-invalid={validation ? 'true' : undefined} type="datetime-local" bind:value={end} on:input={typed} placeholder="now" class="h-7 min-w-0 flex-1 rounded bg-transparent px-1 font-mono text-[12px] text-fg hover:bg-ink-800 focus:bg-ink-800 tab:w-[132px] tab:flex-none" />
  </div>{/if}
  <div role="group" aria-label="Sources" class="col-span-3 grid grid-cols-3 gap-px tab:col-span-1 tab:col-start-2 tab:row-start-1 desk:flex">
    <button type="button" data-source="system" aria-pressed={system} aria-disabled={system && selectedSources === 1 ? 'true' : undefined} title={system && selectedSources === 1 ? 'At least one source stays on' : "NightAgent's own records"} on:click={() => source('system')} class="group flex h-11 min-w-0 items-center justify-center gap-1.5 rounded-bl-[5px] bg-ink-950 px-3 text-faint hover:bg-ink-800 aria-pressed:bg-ink-700 aria-pressed:text-fg tab:h-9 desk:rounded-bl-none"><Icon name="tonight" size="size-3.5 group-aria-pressed:text-accent" />System</button>
    <button type="button" data-source="ui" aria-pressed={ui} aria-disabled={ui && selectedSources === 1 ? 'true' : undefined} title={ui && selectedSources === 1 ? 'At least one source stays on' : 'Errors reported by the page'} on:click={() => source('ui')} class="group flex h-11 min-w-0 items-center justify-center gap-1.5 bg-ink-950 px-3 text-faint hover:bg-ink-800 aria-pressed:bg-ink-700 aria-pressed:text-fg tab:h-9"><Icon name="event" size="size-3.5 group-aria-pressed:text-accent" />UI</button>
    <button type="button" data-source="agent" aria-busy={agent && loading} aria-pressed={agent} aria-disabled={agent && selectedSources === 1 ? 'true' : undefined} title={agent && selectedSources === 1 ? 'At least one source stays on' : 'Every coding-agent session in the range'} on:click={() => source('agent')} class="group flex h-11 min-w-0 items-center justify-center gap-1.5 rounded-br-[5px] bg-ink-950 px-3 text-faint hover:bg-ink-800 aria-pressed:bg-ink-700 aria-pressed:text-fg tab:h-9 desk:rounded-r-[5px]"><Icon name="code" size="size-3.5 group-aria-pressed:text-accent" />Agent{#if agent && loading}…{/if}</button>
  </div>
  {#if loading}<button type="button" class="col-span-3 h-11 bg-ink-950 px-3 font-medium text-warn hover:bg-ink-800 tab:col-span-2 tab:h-9 desk:col-span-1" on:click={onstop}>Stop</button>{/if}
</div>
<p id="logs-range-said" class="order-last w-full basis-full shrink-0 text-[12px] text-bad" class:hidden={!validation} role={validation ? 'alert' : undefined}>{validation}</p>
