<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { streamSSE } from '../api';
  import { notify, resolve } from '../notices';
  import type { LogConnector } from './types';
  import Icon from '../ui/Icon.svelte';
  import IconButton from '../ui/IconButton.svelte';
  import Switch from '../ui/Switch.svelte';
  import { transcriptLine } from './transcript';

  export let run: string;
  export let step: string;
  export let finished = false;
  export let attempts = 1;
  export let currentAttempt = attempts;
  export let connect: LogConnector = streamSSE;
  export let reconnect = true;

  let fullText = '';
  let lastEventID: string | undefined;
  let loading = true;
  let ended = false;
  let error = '';
  let query = '';
  let match = 0;
  let wrap = false;
  let raw = false;
  let follow = true;
  let logElement: HTMLElement;
  let mounted = false;
  let generation = 0;
  let signature = '';
  let controller: AbortController | null = null;
  let loadNoticeKey = '';

  const sleep = (milliseconds: number) => new Promise((resolve) => setTimeout(resolve, milliseconds));
  const endpoint = () => `log/${encodeURIComponent(run)}/${encodeURIComponent(step)}/stream?tail=350000`;

  async function read(id: number, signal: AbortSignal) {
    loading = true;
    ended = false;
    error = '';
    do {
      try {
        for await (const event of connect(endpoint(), { lastEventID, signal })) {
          if (!mounted || id !== generation) return;
          if (event.id && event.id === lastEventID) continue;
          if (event.id) lastEventID = event.id;
          let text = event.data;
          try { text = JSON.parse(event.data) as string; } catch { /* an ordinary SSE payload is already text */ }
          fullText = (fullText + text).slice(-350_000);
          loading = false;
          ended = false;
          error = '';
          resolve(loadNoticeKey);
          if (follow) {
            await tick();
            if (logElement) logElement.scrollTop = logElement.scrollHeight;
          }
        }
        if (!mounted || id !== generation || signal.aborted) return;
        loading = false;
        ended = true;
        if (!reconnect || finished) return;
      } catch (caught) {
        if (!mounted || id !== generation || signal.aborted) return;
        loading = false;
        if (fullText) notify({ tone: 'error', text: 'The live log could not be updated. Try again or check the Activity page.', key: loadNoticeKey });
        else error = caught instanceof Error ? caught.message : String(caught);
        if (!reconnect) return;
      }
      await sleep(500);
    } while (mounted && id === generation);
  }

  function restart() {
    controller?.abort();
    if (loadNoticeKey) resolve(loadNoticeKey);
    loadNoticeKey = `load:live-log:${run}:${step}`;
    controller = new AbortController();
    generation += 1;
    fullText = '';
    lastEventID = undefined;
    query = '';
    match = 0;
    void read(generation, controller.signal);
  }

  onMount(() => {
    mounted = true;
    signature = `${run}\0${step}\0${String(connect)}`;
    restart();
    return () => { mounted = false; generation += 1; controller?.abort(); resolve(loadNoticeKey); };
  });

  $: {
    const next = `${run}\0${step}\0${String(connect)}`;
    if (mounted && next !== signature) {
      signature = next;
      restart();
    }
  }
  $: rawLines = fullText.replace(/\r/g, '').split('\n').filter((line, index, all) => line || index < all.length - 1);
  $: lines = raw ? rawLines : rawLines.map(transcriptLine).filter((line, index) => line || !rawLines[index]);
  $: matches = query ? [...lines.join('\n').toLocaleLowerCase().matchAll(new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').toLocaleLowerCase(), 'g'))].map((item) => item.index ?? 0) : [];
  $: if (match >= matches.length) match = Math.max(0, matches.length - 1);

  function moveMatch(delta: number) {
    if (!matches.length) return;
    match = (match + delta + matches.length) % matches.length;
  }

  function onScroll() {
    const atEnd = logElement.scrollHeight - logElement.scrollTop - logElement.clientHeight < 24;
    if (!atEnd) follow = false;
  }

  function download() {
    const url = URL.createObjectURL(new Blob([fullText], { type: 'text/plain' }));
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = `${step}.log`;
    anchor.click();
    URL.revokeObjectURL(url);
  }
</script>

<section class="overflow-hidden rounded-panel border border-line bg-ink-950" aria-label="Live log viewer">
  <div class="flex flex-wrap items-center gap-2 border-b border-line bg-ink-850 p-2">
    <div class="flex min-w-0 flex-1 basis-60 items-center gap-0.5">
      <label class="relative flex min-w-0 flex-1 items-center">
        <span class="sr-only">Search the log</span>
        <span class="pointer-events-none absolute left-2 text-faint"><Icon name="search" /></span>
        <input bind:value={query} on:keydown={(event) => event.key === 'Enter' && moveMatch(event.shiftKey ? -1 : 1)} type="search" class="input h-7 pr-16 pl-8 font-mono text-xs" aria-label="Search the log" placeholder="Search log" />
        {#if query}<span class="pointer-events-none absolute right-2 font-mono text-xs text-faint">{matches.length ? match + 1 : 0} of {matches.length}</span>{/if}
      </label>
      <span class="contents [&_svg]:rotate-180" data-match="previous"><IconButton label="Previous match" icon="chevron" onclick={() => moveMatch(-1)} /></span>
      <IconButton label="Next match" icon="chevron" onclick={() => moveMatch(1)} />
    </div>
    {#if attempts > 1}
      <div class="rounded-ctl border border-line px-2 py-1 text-xs text-muted" role="group" aria-label="Attempts" title={`Latest attempt ${currentAttempt}`}>
        Attempts 1–{attempts} · combined log
      </div>
    {/if}
    <div class="ml-auto flex items-center gap-0.5"><span class="text-xs text-muted">Raw</span><Switch label="Raw" checked={raw} onchange={(checked) => raw = checked} />
      <button type="button" class="btn-quiet h-7 px-2" aria-pressed={follow} on:click={() => { follow = !follow; if (follow && logElement) logElement.scrollTop = logElement.scrollHeight; }}><Icon name="follow" />Follow</button>
      <button type="button" class="btn-quiet h-7 px-2" aria-pressed={wrap} on:click={() => wrap = !wrap}><Icon name="list" />Wrap</button>
      <IconButton label="Download the log" icon="download" onclick={download} />
    </div>
  </div>
  <div class="flex items-center justify-between gap-3 border-b border-line/60 px-3 py-1.5 text-xs text-faint">
    <span>Lines <span class="font-mono text-muted">{lines.length ? `1–${lines.length}` : '0'}</span> of <span class="font-mono text-muted">{lines.length}</span></span>
    {#if !follow}<button type="button" class="btn-quiet h-7" on:click={() => { follow = true; logElement.scrollTop = logElement.scrollHeight; }}>Resume following</button>{/if}
  </div>
  {#if error}
    <div class="p-4" role="alert"><p class="text-bad">{error}</p><button type="button" class="btn mt-3" on:click={restart}>Try again</button></div>
  {:else if loading && !lines.length}
    <p class="p-4 text-muted" role="status">Connecting to the {finished ? 'completed' : 'live'} log</p>
  {:else if finished && ended && !lines.length}
    <p class="p-4 text-muted" role="status">This step has no log output</p>
  {:else if ended && !lines.length}
    <p class="p-4 text-muted" role="status">Waiting for log output</p>
  {/if}
  <!-- The log is deliberately focusable so keyboard users can scroll and copy it. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex a11y_no_noninteractive_element_interactions -->
  <div
    bind:this={logElement}
    class={`h-[62vh] min-h-[320px] overflow-auto py-1 font-mono text-xs leading-5 desk:h-[540px] ${wrap ? '' : 'whitespace-pre'}`}
    tabindex="0"
    role="log"
    aria-live="off"
    aria-label="Log lines"
    on:keydown={() => undefined}
    on:scroll={onScroll}
    on:wheel={(event) => { if (event.deltaY < 0) follow = false; }}
  >
    {#each lines as line, index (`${index}-${line}`)}
      <div class={`flex min-w-full hover:bg-ink-800/70 ${query && line.toLocaleLowerCase().includes(query.toLocaleLowerCase()) ? 'bg-fg/10' : ''}`}>
        <span class="w-14 flex-none pr-3 text-right text-faint select-none">{index + 1}</span>
        <span class={`min-w-0 pr-6 text-muted ${wrap ? 'flex-1 whitespace-pre-wrap [overflow-wrap:anywhere]' : 'whitespace-pre'}`}>{line}</span>
      </div>
    {/each}
  </div>
</section>
