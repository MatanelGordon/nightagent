<script context="module" lang="ts">
  import type { ChatHistory } from '../engine/chat-budget';
  import type { AskPanelProps, ChatEntry } from './contracts';

  const conversations = new WeakMap<AskPanelProps['db'], {
    load: number; entries: ChatEntry[]; history: ChatHistory; shown: Set<number>;
  }>();
</script>

<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import { NEW_RANGE, QUESTION_CHARS, overviewText, type ChatView } from '../engine';
  import type { ChatQuestion } from '../engine/chat-loop';
  import AskEntry from './AskEntry.svelte';
  import type { LookupNode, RecommendedQuery } from './contracts';
  import { recommendedSQL } from './markdown';

  export let db: AskPanelProps['db'];
  export let page: AskPanelProps['page'];
  export let chat: AskPanelProps['chat'];
  export let open = false;
  export let onclose: AskPanelProps['onclose'] = undefined;
  export let onopenrow: AskPanelProps['onopenrow'] = undefined;
  export let onshowlist: AskPanelProps['onshowlist'] = undefined;
  export let onopensql: AskPanelProps['onopensql'] = undefined;

  let field: HTMLTextAreaElement;
  let question = '';
  const saved = conversations.get(db);
  let entries = saved?.entries ?? [];
  let history = saved?.history ?? [];
  let shown = saved?.shown ?? new Set<number>();
  let current: ChatQuestion | null = null;
  let alert = '';
  let suggestions: string[] = [];
  let suggestedFor = -1;
  let offs: Array<() => void> = [];

  type ChatInfo = { ready?: boolean; code?: string; host?: string; model?: string; reason?: string };
  let infoValue = page.info?.chat as ChatInfo | undefined;
  $: info = infoValue || {};
  $: unavailable = info.ready === false;
  $: host = info.host ? `Your question and excerpts of the loaded rows go to the Logs inquiry model at ${info.host}${info.model ? ` (${info.model})` : ''}. Answers link the rows they used.` : 'Questions go to the Logs inquiry model. Answers link the rows they used.';
  $: if (open) void suggest();

  const count = (value: number, word: string) => `${value.toLocaleString('en-US')} ${word}${value === 1 ? '' : 's'}`;
  const update = () => { entries = [...entries]; };

  function blankEntry(text: string): ChatEntry {
    return { question: text, text: '', lookups: [], recommended: [], shown, running: false, earlier: false, problem: '', settings: false, usage: '' };
  }

  function viewOf(entry: ChatEntry): ChatView {
    return {
      shown: entry.shown,
      step(summary: string, sql?: string) {
        const lookup = { summary, sql, nodes: [] as LookupNode[] };
        entry.lookups.push(lookup); update();
        return { set(text: string) { lookup.summary = text; update(); }, add(node: unknown) { if (node && typeof node === 'object' && 'type' in node) lookup.nodes.push(node as LookupNode); update(); } };
      },
      text(part: string) { entry.text += part; update(); },
      streaming(value: boolean) { entry.running = value; update(); },
      say(text: string, options: { settings?: boolean } = {}) { entry.problem = text; entry.settings = Boolean(options.settings); update(); }
    };
  }

  async function ask(text = question) {
    const asked = String(text || '').trim().slice(0, QUESTION_CHARS);
    if (!asked || current) return;
    if (!db.state.rows) { alert = 'No rows are loaded. Choose a range first.'; return; }
    alert = '';
    const entry = blankEntry(asked);
    entries = [...entries, entry];
    question = '';
    const running = chat.start(asked, viewOf(entry), history);
    current = running;
    await running.finished;
    if (current === running && running.answered) {
      history = [...history, { question: asked, answer: entry.text }];
      await recommend(entry);
    }
    entry.usage = `${count(running.lookups, 'lookup')}, ${count(running.calls, 'call')}, ${(running.spent.prompt + running.spent.completion).toLocaleString('en-US')} tokens`;
    if (current === running) current = null;
    update();
  }

  async function recommend(entry: ChatEntry) {
    const queries: RecommendedQuery[] = recommendedSQL(entry.text).map(sql => ({ sql }));
    entry.recommended = queries; update();
    for (const query of queries) {
      const problem = await db.check(query.sql).catch(error => ({ message: (error as Error).message }));
      if (problem) query.problem = problem.message;
      update();
    }
  }

  async function queryAction(entry: ChatEntry, sql: string, action: 'editor' | 'run' | 'list') {
    if (action === 'editor') { onopensql?.(sql); page.openSql(sql); return; }
    if (action === 'list') { await page.setFilter({ sql }); onshowlist?.(sql); return; }
    const query = entry.recommended.find(item => item.sql === sql);
    if (!query) return;
    try { query.result = await db.query(sql, { owner: 'sql', limit: 20 }); query.problem = undefined; }
    catch (error) { query.problem = (error as Error).message; }
    update();
  }

  async function clear() {
    await chat.stop(current, 'Stopped.');
    current = null; entries = []; history = []; shown = new Set(); alert = '';
    await tick(); field?.focus();
  }

  async function stop() { await chat.stop(current, 'Stopped. What was found so far stays.'); }

  function close() { onclose?.(); open = false; }
  function keydown(event: KeyboardEvent) {
    if (event.key === 'Escape' && open) { event.preventDefault(); close(); return; }
    if (event.currentTarget === field && event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); void ask(); }
  }

  function earlierRange() {
    void chat.stop(current, NEW_RANGE);
    current = null; history = []; shown = new Set(); suggestions = []; suggestedFor = -1;
    entries.forEach(entry => { entry.earlier = true; entry.shown = new Set(); });
    update();
  }

  async function suggest() {
    if (!open || current || !db.state.rows || suggestedFor === db.state.load) return;
    suggestedFor = db.state.load;
    try {
      const answer = await db.query("select (select group_concat(step, char(10)) from (select step from logs where event = 'step.failed' and step is not null group by step order by max(ts) desc limit 2)), (select count(*) from logs where level in ('error', 'warn')), (select count(*) from steps), (select count(*) from logs where event like 'report.%'), (select count(*) from logs where event = 'schedule.triggered')", { owner: 'chat', limit: 1 });
      const [failed, problems, steps, reports, schedules] = answer.rows[0] || [];
      const next = String(failed || '').split('\n').filter(Boolean).map(step => `Why did ${step.replace(/\.md$/, '')} fail?`);
      if (!next.length && problems) next.push('What went wrong in this range?');
      if (steps) next.push('Which step took the longest?');
      if (reports) next.push('How many tokens did the reports use?');
      if (schedules) next.push('Did the nightly run start on time?');
      suggestions = next.slice(0, 4);
    } catch { suggestedFor = -1; }
  }

  function openRow(id: number) { onopenrow?.(id); page.showRow(id); }

  function follow(node: HTMLElement) {
    let atEnd = true;
    const scrolled = () => { atEnd = node.scrollHeight - node.scrollTop - node.clientHeight < 40; };
    node.addEventListener('scroll', scrolled);
    const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(() => { if (atEnd) node.scrollTop = node.scrollHeight; }) : null;
    observer?.observe(node);
    return { destroy() { node.removeEventListener('scroll', scrolled); observer?.disconnect(); } };
  }

  onMount(() => {
    if (saved && saved.load !== db.state.load) earlierRange();
    page.register('ask', { show(input: unknown = {}) { open = true; question = String((input as { text?: string }).text || '').slice(0, QUESTION_CHARS); void tick().then(() => field?.focus()); }, stop: () => chat.stop(current, NEW_RANGE),
      test: { overviewText }
    } as Parameters<typeof page.register>[1]);
    offs = [page.on('load', earlierRange), page.on('rows', () => { void suggest(); }), page.on('info', value => { infoValue = (value as { chat?: ChatInfo } | null)?.chat; })];
    void suggest();
  });
  onDestroy(() => {
    offs.forEach(off => off());
    void chat.stop(current, 'Stopped.');
    conversations.set(db, { load: db.state.load, entries, history, shown });
  });
</script>

<svelte:window on:keydown={keydown} />
{#if open}
  <div id="logs-panel-ask" role="dialog" aria-modal="false" aria-labelledby="ask-title" aria-busy={current !== null} class="chat fixed inset-x-3 bottom-5 top-5 z-50 flex min-w-0 flex-col rounded-float border border-line-strong bg-ink-800 pb-[env(safe-area-inset-bottom)] shadow-float tab:inset-auto tab:bottom-6 tab:right-6 tab:max-h-[min(700px,calc(100dvh-96px))] tab:w-[440px] tab:pb-0">
    <header class="flex h-12 flex-none items-center gap-2 border-b border-line pl-4 pr-2">
      <span class="text-accent" aria-hidden="true">✦</span><h2 id="ask-title" class="text-[14px] font-semibold">Ask</h2>
      {#if info.model}<span class="truncate font-mono text-[11px] text-faint">{info.model}</span>{/if}
      <button type="button" class="btn-quiet ml-auto px-2" aria-label="Clear the conversation" data-chat="new" on:click={clear}>Clear</button>
      <button type="button" class="btn-icon" data-log="close-ask" aria-label="Close Ask" on:click={close}>×</button>
    </header>
    <div class="chat-scroll min-h-0 flex-1 overflow-y-auto px-4 py-4" data-chat-scroll use:follow>
      {#if unavailable}
        <p class="chat-off text-bad">{info.code === 'no_model' ? 'Ask is off.' : info.reason || 'Ask is not available.'} <a class="text-info hover:underline" href="#settings/models">Choose a model for Logs inquiry</a></p>
      {:else}
        <p class="chat-host text-[12px] leading-snug text-faint">{host}</p>
        {#if suggestions.length}<div class="chat-suggest mt-3 flex flex-wrap gap-1.5" aria-label="Suggested questions">{#each suggestions as suggestion}<button type="button" class="chat-suggestion chip" data-chat="suggestion" on:click={() => ask(suggestion)}>{suggestion}</button>{/each}</div>{/if}
      {/if}
      {#if entries.length}<ol class="chat-log m-0 list-none p-0" aria-label="Questions and answers">{#each entries as entry, index}{#if entry.earlier && (index === 0 || !entries[index - 1].earlier)}<li class="chat-earlier my-3 border-b border-line pb-1 text-[11px] uppercase tracking-wide text-faint" role="separator">Earlier range</li>{/if}<AskEntry {entry} onrow={openRow} onquery={(sql, action) => queryAction(entry, sql, action)} />{/each}</ol>{/if}
      <p class="sr-only" aria-live="polite">{entries.at(-1)?.text || ''}</p>
    </div>
    {#if !unavailable}
      <form class="chat-form flex-none border-t border-line p-3" on:submit={(event) => { event.preventDefault(); void ask(); }}>
        <label for="chat-question" class="sr-only">Your question</label>
        <div class="rounded-ctl border border-line-strong bg-ink-950 focus-within:border-accent/60">
          <textarea bind:this={field} bind:value={question} id="chat-question" data-chat-field rows="2" maxlength={QUESTION_CHARS} class="block w-full resize-none bg-transparent px-3 pt-2 text-[13px] text-fg placeholder:text-faint focus-visible:outline-none" placeholder="Ask a follow-up about these rows" on:keydown={keydown}></textarea>
          <div class="flex items-center gap-2 px-2 pb-2"><span class="hidden pl-1 text-[11px] text-faint tab:inline">↵ to ask · ⇧↵ new line</span><button type="button" class="btn ml-auto h-7" data-chat="stop" hidden={!current} on:click={stop}>Stop</button><button type="submit" class="btn-primary ml-auto h-7" data-chat="ask" disabled={current !== null}>Ask</button></div>
        </div>
      </form>
    {/if}
    {#if alert}<p class="absolute bottom-20 left-3 right-3 rounded-ctl border border-bad/40 bg-ink-850 p-2 text-bad" role="alert">{alert}</p>{/if}
  </div>
{/if}
