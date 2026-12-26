<script context="module" lang="ts">
  import type { QueryResult as KeptQueryResult } from '../engine';

  const kept = { value: undefined as string | undefined, result: null as KeptQueryResult | null, resultSQL: '', status: '', message: '' };
</script>

<script lang="ts">
  import { duration } from '../../lib/format';
  import { onDestroy, onMount, tick } from 'svelte';
  import { plural } from '../../lib/format';
  import type { QueryResult } from '../engine';
  import { DEFAULT_SQL, recentQueries, rememberQuery, SQL_EXAMPLES } from './examples';
  import type { Monaco, MonacoEditor, MonacoLoader, SqlTabProps } from './contracts';
  import SqlMenu from './SqlMenu.svelte';
  import SqlResult from './SqlResult.svelte';

  export let db: SqlTabProps['db'];
  export let page: SqlTabProps['page'];
  export let active = false;
  export let compact = false;
  export let persist = false;
  export let loadedRows = 0;
  export let loadMonaco: MonacoLoader = async () => { throw new Error('monaco-editor@0.58.0 is not installed'); };
  export let onshowlist: SqlTabProps['onshowlist'] = undefined;
  export let onopenrow: SqlTabProps['onopenrow'] = undefined;
  export let onactivate: SqlTabProps['onactivate'] = undefined;

  let root: HTMLElement;
  let plain: HTMLTextAreaElement;
  let monacoBox: HTMLDivElement;
  let value = persist ? kept.value ?? DEFAULT_SQL : DEFAULT_SQL;
  let editorKind: 'plain' | 'loading' | 'monaco' = 'plain';
  let monaco: Monaco | null = null;
  let editor: MonacoEditor | null = null;
  let languageWatch: { dispose(): void } | null = null;
  let started = false;
  let busy = false;
  let owner = '';
  let status = persist ? kept.status : '';
  let message = persist ? kept.message : '';
  let note = '';
  let result: QueryResult | null = persist ? kept.result : null;
  let resultSQL = persist ? kept.resultSQL : '';
  let recent = recentQueries();
  let offLoad: () => void = () => undefined;
  let offKey: () => void = () => undefined;

  $: if (active && !started) startEditor();
  $: if (persist) Object.assign(kept, { value, result, resultSQL, status, message });

  function selectedSQL(): string {
    if (editor) {
      const selection = editor.getSelection();
      const model = editor.getModel();
      return selection && !selection.isEmpty() ? model.getValueInRange(selection) : model.getValue();
    }
    return plain && plain.selectionEnd > plain.selectionStart ? value.slice(plain.selectionStart, plain.selectionEnd) : value;
  }

  function setSQL(sql: string) {
    value = sql;
    if (!editor) {
      void tick().then(() => plain?.setSelectionRange(sql.length, sql.length));
      return;
    }
    const model = editor.getModel();
    editor.pushUndoStop();
    editor.executeEdits('logs-sql', [{ range: model.getFullModelRange(), text: sql }]);
    editor.pushUndoStop();
    const end = model.getPositionAt(sql.length);
    editor.setSelection(new monaco!.Selection(end.lineNumber, end.column, end.lineNumber, end.column));
    editor.revealPosition(end);
  }

  async function startEditor() {
    started = true;
    if (compact) return;
    editorKind = 'loading';
    try {
      monaco = await loadMonaco();
      if (!root?.isConnected) return;
      const sqlite = page.part('sqlite') as unknown as { language?: (value: Monaco) => { id: string; theme: string; watch(value: MonacoEditor): { dispose(): void } } } | null;
      const language = sqlite?.language?.(monaco);
      editor = monaco.editor.create(monacoBox, {
        value, language: language?.id || 'plaintext', theme: language?.theme || 'vs-dark', ariaLabel: 'SQL query', automaticLayout: true,
        minimap: { enabled: false }, scrollBeyondLastLine: false, wordWrap: 'on', fontSize: 14, fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--font-mono') || '"JetBrains Mono", monospace',
        renderLineHighlight: 'line', overviewRulerLanes: 0, padding: { top: 8, bottom: 8 }, tabFocusMode: true,
        quickSuggestions: { other: 'on', comments: 'off', strings: 'on' }, suggestOnTriggerCharacters: true, hover: { delay: 300 }
      });
      const runFromEditor = () => { editor?.trigger('logs-sql', 'hideSuggestWidget', {}); void run(); };
      editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, runFromEditor);
      editor.addCommand(monaco.KeyMod.WinCtrl | monaco.KeyCode.Enter, runFromEditor);
      languageWatch = language?.watch(editor) || null;
      editorKind = 'monaco';
      document.fonts?.ready.then(() => monaco?.editor.remeasureFonts?.());
    } catch {
      editorKind = 'plain';
      note = 'The editor could not be loaded, so this is a plain text field. Run, Stop, Examples and Recent work the same.';
    }
  }

  function errorText(error: unknown): string {
    const problem = error as Error & { kind?: string };
    if (problem.kind === 'refused' && /readonly/i.test(problem.message)) return 'Only SELECT, WITH and EXPLAIN work here.';
    if (problem.kind === 'time' || problem.kind === 'stopped') return `${problem.message} The rows are loaded again from what the page received, with the same numbers.`;
    if (problem.kind === 'replaced') return 'A new range replaced the rows. Run the query again.';
    return problem.message || String(error);
  }

  async function run(sql?: string) {
    if (busy) return;
    let statement = sql;
    try { statement ??= selectedSQL(); }
    catch (error) { message = errorText(error); return; }
    if (!statement.trim()) { message = 'Write a query first.'; return; }
    busy = true;
    owner = 'sql';
    message = '';
    status = 'Running…';
    try {
      const answer = await db.query(statement, { owner: 'sql' });
      rememberQuery(statement);
      recent = recentQueries();
      result = answer;
      resultSQL = statement.trim();
      status = `${answer.more ? 'The first ' : ''}${answer.rows.length.toLocaleString('en-US')} ${answer.rows.length === 1 ? 'row' : 'rows'} · ${duration(answer.ms)}`;
    } catch (error) {
      message = errorText(error);
      status = result ? `${result.rows.length.toLocaleString('en-US')} ${result.rows.length === 1 ? 'row' : 'rows'} · ${duration(result.ms)}` : '';
    } finally {
      busy = false;
      owner = '';
    }
  }

  async function stop() {
    if (!owner) return;
    await db.stopQuery(owner);
  }

  async function showInList() {
    if (!result || result.columns.indexOf('id') < 0) return;
    busy = true; message = ''; status = 'Finding the rows for the list…';
    try {
      const answer = await page.setFilter({ sql: resultSQL });
      status = `The list shows the ${answer.count.toLocaleString('en-US')} ${answer.count === 1 ? 'row' : 'rows'} of this query.`;
      onshowlist?.(resultSQL);
    } catch (error) { message = errorText(error); }
    finally { busy = false; }
  }

  async function download(kind: 'csv' | 'jsonl') {
    if (!result) return;
    busy = true; owner = 'sql'; message = ''; status = 'Making the file…';
    try {
      const answer = await db.export(resultSQL, kind);
      const address = URL.createObjectURL(answer.blob);
      const link = document.createElement('a');
      link.href = address;
      link.download = `nightagent-query-${new Date().toISOString().replace(/\D/g, '').slice(0, 14)}.${kind}`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(address), 60_000);
      status = answer.complete ? `Downloaded ${answer.rows.toLocaleString('en-US')} ${answer.rows === 1 ? 'row' : 'rows'} as ${kind === 'csv' ? 'CSV' : 'JSON lines'}.`
        : `The download stopped at 200 MB. It has ${answer.rows.toLocaleString('en-US')} rows.`;
    } catch (error) { message = errorText(error); }
    finally { busy = false; owner = ''; }
  }

  function clearResult() {
    result = null; resultSQL = ''; status = ''; message = '';
  }

  function keydown(event: KeyboardEvent) {
    const focused = document.activeElement as HTMLElement | null;
    const editing = focused === plain || focused?.matches('.native-edit-context') || Boolean(focused?.closest('.monaco-editor'));
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && active && editing) {
      event.preventDefault();
      editor?.trigger('logs-sql', 'hideSuggestWidget', {});
      void run().catch(error => { message = errorText(error); });
    }
  }

  function openRow(id: number) { onopenrow?.(id); page.showRow(id); }

  function copyResult() {
    if (!result) return;
    void navigator.clipboard?.writeText([result.columns, ...result.rows].map(row => row.join('\t')).join('\n'));
  }

  const recentItem = (sql: string) => {
    const label = sql.split('\n')[0];
    return { label, detail: sql === label ? '' : sql, value: sql };
  };

  onMount(() => {
    window.addEventListener('keydown', keydown, true);
    offKey = () => window.removeEventListener('keydown', keydown, true);
    page.register('sql', { show(input: unknown = {}) {
      const next = input as { sql?: string; run?: boolean };
      onactivate?.();
      if (typeof next.sql === 'string') setSQL(next.sql);
      if (next.run) void stop().then(() => run(typeof next.sql === 'string' ? next.sql : undefined));
    }, stop,
    test: {
      get kind() { return editorKind; },
      get monaco() { return monaco; },
      get editor() { return editor; },
      getText: () => editor?.getModel().getValue() ?? value,
      clearOutput() { status = ''; message = ''; },
      setText(sql: string, from = sql.length, to = from) {
        setSQL(sql);
        if (editor && monaco) {
          const model = editor.getModel();
          const start = model.getPositionAt(from);
          const end = model.getPositionAt(to);
          editor.setSelection(new monaco.Selection(start.lineNumber, start.column, end.lineNumber, end.column));
          editor.focus();
        } else void tick().then(() => { plain.focus(); plain.setSelectionRange(from, to); });
      },
      markers: () => monaco?.editor.getModelMarkers?.({ owner: 'sqlite' }) || []
    } } as Parameters<typeof page.register>[1]);
    offLoad = page.on('load', clearResult);
  });

  onDestroy(() => {
    if (persist && editor) kept.value = editor.getModel().getValue();
    offKey(); offLoad(); languageWatch?.dispose(); editor?.dispose();
  });
</script>

<section bind:this={root} class="logs-sql min-w-0" class:hidden={!active} data-area="sql" aria-label="SQL editor" aria-busy={busy} data-editor={editorKind}>
  <div class="-mx-4 overflow-visible border-y border-line bg-ink-950 tab:mx-0 tab:rounded-panel tab:border">
    <div class="flex flex-wrap items-center gap-1 border-b border-line px-2 py-1.5">
      <button type="button" class="btn-primary" data-log="sql-run" aria-keyshortcuts="Control+Enter Meta+Enter" disabled={busy} on:click={() => run()}>Run <span class="hidden rounded-tight border border-accent-ink/25 px-1 font-mono text-xs text-accent-ink/70 tab:inline" aria-hidden="true">⌘↵</span></button>
      <button type="button" class="btn" data-log="sql-stop" disabled={!owner} on:click={stop}>Stop</button>
      <SqlMenu name="examples" label="Examples" items={SQL_EXAMPLES.map(example => ({ label: example.title, detail: example.sql.split('\n')[0], value: example.sql }))} onselect={(sql) => { setSQL(sql); void run(sql); }} />
      <SqlMenu name="recent" label="Recent" items={recent.map(recentItem)} empty="No queries yet. The last 20 that ran are kept in this browser." onselect={(sql) => { setSQL(sql); void run(sql); }} />
      <span class="ml-auto hidden pr-2 text-xs text-faint tab:inline">Read only · over the {plural(loadedRows, 'loaded row')}</span>
    </div>
    <label class="sr-only" for="logs-sql-text">SQL query</label>
    <textarea bind:this={plain} bind:value id="logs-sql-text" class="logs-sql-plain min-h-[170px] w-full resize-y bg-ink-950 px-3 py-2 font-mono text-sm leading-relaxed text-fg focus:outline-none" class:hidden={editorKind === 'monaco'} rows="7" spellcheck="false" autocapitalize="off" autocomplete="off"></textarea>
    <div bind:this={monacoBox} class="logs-sql-monaco h-[250px] bg-ink-950" class:hidden={editorKind !== 'monaco'}></div>
    {#if note}<p class="logs-sql-note m-0 border-t border-line px-3 py-2 text-xs text-faint">{note}</p>{/if}
  </div>

  {#if message}<p class="logs-sql-message mt-3 text-bad" role="alert">{message}</p>{/if}
  <p class="logs-sql-status mt-3 min-h-5 text-xs text-muted" role="status">{status}</p>

  {#if result}
    <section class="logs-sql-result mt-2" aria-labelledby="sql-result-title">
      <div class="mb-1 flex flex-wrap items-center gap-2">
        <h2 id="sql-result-title" class="text-sm font-semibold">Result</h2>
        {#if result.more}<span class="logs-sql-more text-xs text-faint">The query has more than {result.rows.length.toLocaleString('en-US')} rows. Actions use all of them.</span>{/if}
        <div class="ml-auto flex items-center">
          {#if result.columns.includes('id')}<button type="button" class="btn-quiet" data-log="sql-list" on:click={showInList}>Show in list</button>{/if}
          <button type="button" class="btn-quiet" on:click={copyResult}>Copy</button>
          <SqlMenu name="download" label="Download" align="end" items={[{ label: 'CSV', value: 'csv' }, { label: 'JSON lines', value: 'jsonl' }]} onselect={(kind) => download(kind as 'csv' | 'jsonl')} />
        </div>
      </div>
      <SqlResult {result} sql={resultSQL} onopenrow={openRow} />
    </section>
  {/if}
</section>
