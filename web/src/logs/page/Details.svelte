<script lang="ts">
  import { tick } from 'svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import type { LogEventInfo, LogFilter, LogRow, LogsInfo } from '../engine';
  import { shortTime } from './time';

  export let row: LogRow | null = null;
  export let info: LogsInfo | null = null;
  export let filter: LogFilter = {};
  export let zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  export let rawError = '';
  export let outputNote = '';
  export let stepStart = 0;
  export let rangeFrom = 0;
  export let hidden = false;
  export let open = false;
  // sourceGone: the source of the row is no longer set up, so it has no settings to open.
  export let sourceGone = false;
  export let onclose: () => void = () => undefined;
  export let onnarrow: (filter: LogFilter) => void = () => undefined;
  export let onask: (text: string) => void = () => undefined;
  export let onfailed: (row: LogRow) => void = () => undefined;
  export let onraw: (row: LogRow, view: 'text' | 'line') => void = () => undefined;
  export let onloadstep: (row: LogRow) => void = () => undefined;
  export let onclear: () => void = () => undefined;

  const hintFor = (registry: LogEventInfo | undefined, data: Record<string, unknown>) => registry?.hint || Object.entries(registry?.hints || {}).find(([condition]) => {
    const [key, value] = condition.split('=');
    return String(data[key]) === value;
  })?.[1] || '';
  let copied = '';
  let back: HTMLButtonElement;
  $: registry = (info?.events || []).find((item) => item.name === row?.event) as LogEventInfo | undefined;
  $: data = row?.data && typeof row.data === 'object' ? row.data as Record<string, unknown> : {};
  $: hint = hintFor(registry, data);
  $: fields = row ? Object.entries({ run: row.run, step: row.step, session: row.session, schedule: row.schedule, src: row.src, ...data }).filter(([name, value]) => name !== 'last_lines' && value !== null && value !== undefined && value !== '') : [];
  $: if (open && row && typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 619px)').matches) void tick().then(() => back?.focus());

  function keydown(event: KeyboardEvent) { if (open && event.key === 'Escape') { event.preventDefault(); onclose(); } }
  async function copy() {
    if (!row) return;
    try { await navigator.clipboard.writeText(JSON.stringify(row, null, 2)); copied = 'Copied.'; }
    catch { copied = 'The browser did not allow copying.'; }
  }

  function isNarrowed(fragment: LogFilter, keys: (keyof LogFilter)[]): boolean {
    return keys.every((key) => JSON.stringify(filter[key] ?? null) === JSON.stringify(fragment[key] ?? null));
  }

  function narrow(fragment: LogFilter, keys: (keyof LogFilter)[]) {
    const active = isNarrowed(fragment, keys);
    const next = { ...filter };
    for (const key of keys) delete next[key];
    if (!active) Object.assign(next, fragment);
    onnarrow(next);
  }
</script>

<svelte:window on:keydown={keydown} />
{#if open && row}
  <div role="dialog" aria-modal="true" aria-label={`Details of row ${row.id}`} class="logs-details fixed inset-y-0 right-0 z-40 flex min-h-0 w-full flex-col bg-ink-800 tab:w-[440px] tab:border-l tab:border-line-strong tab:shadow-float desk:static desk:z-auto desk:w-auto desk:rounded-panel desk:border desk:border-line desk:shadow-none">
    <header class="flex h-12 flex-none items-center gap-2 border-b border-line px-2 desk:px-4"><button bind:this={back} type="button" class="btn-quiet desk:hidden" aria-label="Back" on:click={onclose}>← Back</button><span class="font-mono text-[12px] text-faint">Row #{row.id}</span><button type="button" class="btn-icon ml-auto hidden desk:inline-grid desk:-mr-2" aria-label="Close details" on:click={onclose}><Icon name="x" /></button></header>
    <div class="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4">
      <section><p class="st"><i class={`dot ${row.level === 'error' ? 'bg-bad' : row.level === 'warn' ? 'bg-warn' : 'bg-info'}`}></i><span class:text-bad={row.level === 'error'}>{row.level}</span><span class="text-faint">· {shortTime(row.ts, zone, true)}.{String(new Date(row.ts).getMilliseconds()).padStart(3, '0')}</span></p><h2 class="mt-1.5 font-mono text-[15px] font-semibold text-fg">{row.event}</h2>{#if registry?.meaning}<p class="mt-1 text-[13px] text-muted">{registry.meaning}</p>{/if}</section>
      <p class="rounded-ctl border border-line bg-ink-950 px-3 py-2.5 font-mono text-[12px] leading-relaxed text-fg">{row.message}</p>
      {#if row.event === 'session.tool_failed' && data.input}<p class="text-[13px] text-muted">The command: <code>{String(data.input)}</code></p>{/if}
      {#if row.exact === 0}<p class="text-[12px] text-faint">≈ The time of this row is estimated. Its session line has no time of its own.</p>{/if}
      {#if rawError}<p class="logs-raw text-[13px] text-bad" role="alert">{rawError}</p>{/if}
      {#if outputNote}<p class="text-[13px] text-muted">{outputNote}</p>{/if}
      {#if stepStart > 0 && rangeFrom > stepStart}<div class="space-y-2 text-[13px] text-muted"><p>This step began before the range, at {shortTime(stepStart, zone, true)}.</p><button type="button" class="btn" on:click={() => onloadstep(row!)}>Load the whole step</button></div>{/if}
      {#if hidden}<div class="space-y-2 text-[13px] text-muted"><p>The current filter hides this row.</p><button type="button" class="btn" on:click={onclear}>Clear filters</button></div>{/if}
      {#if hint}<section class="border-l-2 border-accent/70 pl-3" aria-labelledby={`what-to-do-${row.id}`}><h3 id={`what-to-do-${row.id}`} class="text-[11px] font-semibold uppercase tracking-wider text-faint">What to do</h3><p class="mt-1 text-[13px] text-fg"><span class="sr-only">What to do:</span>{' '}{hint}</p></section>{/if}
      {#if fields.length}<section aria-labelledby={`fields-${row.id}`}><h3 id={`fields-${row.id}`} class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-faint">Fields</h3><dl class="kv gap-x-5 font-mono text-[12px]">{#each fields as [name, value]}<dt>{name}</dt><dd>{#if typeof value === 'object'}<pre class="overflow-x-auto whitespace-pre-wrap [overflow-wrap:anywhere]">{JSON.stringify(value, null, 2)}</pre>{:else}{String(value)}{/if}</dd>{/each}</dl></section>{/if}
      {#if Array.isArray(data.last_lines) || typeof data.last_lines === 'string'}<section aria-labelledby={`last-lines-${row.id}`}><h3 id={`last-lines-${row.id}`} class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-faint">Last lines</h3><pre class="overflow-x-auto rounded-ctl border border-line bg-ink-950 px-3 py-2 font-mono text-[11.5px] leading-[18px] text-muted">{Array.isArray(data.last_lines) ? data.last_lines.join('\n') : data.last_lines}</pre></section>{/if}
    </div>
    <footer class="flex-none space-y-2 border-t border-line px-4 py-3 pb-[max(12px,env(safe-area-inset-bottom))]">
      <div class="flex min-w-0 items-center gap-2 overflow-x-auto"><span class="flex-none text-[12px] text-faint">Narrow to</span><div class="seg flex-none" role="group" aria-label="Narrow to"><button type="button" class="seg-item px-2" aria-label="Only this event" aria-pressed={isNarrowed({ events: [row.event] }, ['events'])} on:click={() => narrow({ events: [row!.event] }, ['events'])}>Event</button>{#if row.run}<button type="button" class="seg-item px-2" aria-label="Only this run" aria-pressed={isNarrowed({ run: String(row.run), step: undefined }, ['run', 'step'])} on:click={() => narrow({ run: String(row!.run) }, ['run', 'step'])}>Run</button>{/if}{#if row.run && row.step}<button type="button" class="seg-item px-2" aria-label="Only this step" aria-pressed={isNarrowed({ run: String(row.run), step: String(row.step) }, ['run', 'step'])} on:click={() => narrow({ run: String(row!.run), step: String(row!.step) }, ['run', 'step'])}>Step</button>{/if}{#if row.session}<button type="button" class="seg-item px-2" aria-label="Only this session" aria-pressed={isNarrowed({ session: String(row.session) }, ['session'])} on:click={() => narrow({ session: String(row!.session) }, ['session'])}>Session</button>{/if}{#if row.source}<button type="button" class="seg-item px-2" aria-label="Only this source" aria-pressed={isNarrowed({ source: String(row.source) }, ['source'])} on:click={() => narrow({ source: String(row!.source) }, ['source'])}>Source</button>{/if}<button type="button" class="seg-item px-2" aria-label="Around this moment" aria-pressed={isNarrowed({ from: row.ts - 120_000, to: row.ts + 120_001 }, ['from', 'to'])} on:click={() => narrow({ from: row!.ts - 120_000, to: row!.ts + 120_001 }, ['from', 'to'])}>±2 min</button></div></div>
      <div class="-mx-2 flex flex-wrap items-center"><button type="button" class="btn-quiet px-2" aria-label="Copy as JSON" on:click={copy}><Icon name="copy" />Copy</button><button type="button" class="btn-quiet px-2" aria-label="Ask about this" on:click={() => onask(`What happened in row #${row!.id} (${row!.event})?`)}><Icon name="ask" />Ask</button>{#if row.run && row.step}<a class="btn-quiet px-2" href={`#step/${encodeURIComponent(String(row.run))}/${encodeURIComponent(String(row.step))}`}><Icon name="open" />Open step</a>{/if}{#if row.source && !sourceGone}<a class="btn-quiet px-2" href="#settings/sources"><Icon name="sources" />Open its settings</a>{/if}{#if String(row.ref).startsWith('s:')}<button type="button" class="btn-quiet px-2" on:click={() => onraw(row!, 'text')}><Icon name="prompts" />Full text</button><button type="button" class="btn-quiet px-2" on:click={() => onraw(row!, 'line')}><Icon name="code" />Raw line</button>{/if}{#if row.run && row.step && ['step.failed', 'step.retrying', 'step.waiting'].includes(row.event)}<button type="button" class="btn-quiet px-2 text-bad hover:bg-bad/10 hover:text-bad" aria-label="Failed commands of this step" on:click={() => onfailed(row!)}><Icon name="terminal" />Failed commands</button>{/if}</div>
      <p class="min-h-5 text-[12px] text-faint" role="status" aria-live="polite">{copied}</p>
    </footer>
  </div>
{/if}
