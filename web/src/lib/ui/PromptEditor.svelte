<script context="module" lang="ts">
  let editors = 0;
</script>

<script lang="ts">
  // The one editor of a prompt: a window as an editor on a Mac has it, around a plain text field.
  import { afterUpdate } from 'svelte';
  import { plural } from '../format';
  import { cursorAt, fileTitle, lineCount } from './prompt-editor';
  import Tabs from './Tabs.svelte';

  export let body = '';
  export let name = '';
  export let dirty = false;
  export let readOnly = false;
  export let view: 'write' | 'preview' = 'write';
  export let onedit: (value: string) => void = () => undefined;
  export let id: string | undefined = undefined;
  export let label = 'Prompt text';
  export let required = false;
  export let invalid = false;
  export let describedby: string | undefined = undefined;

  // Every number is an element: a text as long as this is not worth the time they take at each key.
  const maxNumbered = 5000, maxNumberedText = 200_000;
  const panel = `prompt-editor-${++editors}`;
  const tabs = [{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }];

  let field: HTMLTextAreaElement | undefined;
  let gutter: HTMLElement | undefined;
  let cursor = { line: 1, column: 1 };

  $: count = lineCount(body);
  $: numbered = count <= maxNumbered && body.length <= maxNumberedText ? body.split(/\r\n?|\n/) : [];

  function follow() {
    if (!field) return;
    const at = cursorAt(field.value, field.selectionDirection === 'backward' ? field.selectionStart : field.selectionEnd);
    if (at.line !== cursor.line || at.column !== cursor.column) cursor = at;
  }
  function align() {
    if (field && gutter) gutter.scrollTop = field.scrollTop;
  }
  afterUpdate(() => { follow(); align(); });

  function markdown(value: string) {
    const inline = (line: string) => line
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/`([^`]+)`/g, '<code>$1</code>')
      .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
      .replace(/_([^_]+)_|\*([^*]+)\*/g, '<em>$1$2</em>');
    return value.split(/\r?\n/).map((line) => {
      const heading = /^(#{1,6})\s+(.+)$/.exec(line);
      if (heading) return `<h${heading[1].length}>${inline(heading[2])}</h${heading[1].length}>`;
      if (/^>\s?/.test(line)) return `<blockquote>${inline(line.replace(/^>\s?/, ''))}</blockquote>`;
      if (/^[-*]\s+/.test(line)) return `<p>• ${inline(line.replace(/^[-*]\s+/, ''))}</p>`;
      return line ? `<p>${inline(line)}</p>` : '<br>';
    }).join('');
  }
</script>

<svelte:document on:selectionchange={follow} />
<svelte:window on:resize={align} />

<div class="editor" class:editor-invalid={invalid}>
  <div class="editor-title">
    <span class="editor-lights" aria-hidden="true"><i class="bg-bad"></i><i class="bg-warn"></i><i class="bg-ok"></i></span>
    <span class="editor-name"><span class="truncate" title={fileTitle(name)}>{fileTitle(name)}</span>{#if dirty}<i class="dot bg-fg" role="img" aria-label="Unsaved changes" title="Unsaved changes"></i>{/if}</span>
  </div>
  <div class="editor-tabs"><Tabs label="Editor view" {tabs} value={view} {panel} onchange={(next) => view = next as typeof view} /></div>
  {#if view === 'write'}
    <div class="editor-body" role="tabpanel" id={panel} aria-labelledby={`${panel}-write`}>
      <textarea {id} bind:this={field} class="editor-text editor-field" value={body} {required} readonly={readOnly} aria-label={label} aria-invalid={invalid ? 'true' : undefined} aria-describedby={describedby} on:input={(event) => { onedit(event.currentTarget.value); follow(); }} on:scroll={align}></textarea>
      <!-- A line lies here a second time, unseen and in an attribute, so that its number is as high as the line when it wraps. -->
      <div class="editor-text editor-lines" bind:this={gutter} aria-hidden="true">{#each numbered as line}<div data-line={line}></div>{/each}</div>
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div class="editor-preview" role="tabpanel" id={panel} aria-labelledby={`${panel}-preview`} tabindex="0">{@html markdown(body)}</div>
  {/if}
  <div class="editor-status"><span class="editor-extra">Markdown</span><span class="ml-auto">{#if view === 'write'}Ln {cursor.line}, Col {cursor.column}{/if}</span><span class:editor-extra={view === 'write'}>{plural(count, 'line')}</span><span class="editor-extra">UTF-8</span></div>
</div>

<style>
  .editor { min-width: 0; overflow: hidden; border: 1px solid var(--color-line-strong); border-radius: 10px; background: var(--color-ink-950); box-shadow: 0 10px 28px color-mix(in srgb, var(--color-ink-950) 60%, transparent); }
  .editor-invalid { border-color: var(--color-bad); }
  /* Equal sides keep the name in the middle of the bar, whatever the lights take. */
  .editor-title { display: grid; grid-template-columns: 1fr minmax(0, auto) 1fr; align-items: center; gap: 12px; height: 36px; padding: 0 12px; background: var(--color-ink-700); }
  .editor-lights { display: flex; gap: 8px; }
  .editor-lights i { width: 12px; height: 12px; border-radius: 50%; }
  .editor-name { grid-column: 2; display: flex; min-width: 0; align-items: center; gap: 8px; font-family: var(--font-mono); font-size: var(--text-xs); color: var(--color-muted); }
  .editor-tabs { background: var(--color-ink-800); }
  .editor-tabs :global(.tabs) { gap: 0; }
  .editor-tabs :global(.tab) { border: 0; border-top: 2px solid transparent; border-right: 1px solid var(--color-line); font-size: var(--text-xs); }
  .editor-tabs :global(.tab[aria-selected="true"]) { border-top-color: var(--color-accent); background: var(--color-ink-950); }
  .editor-tabs :global(.tab:focus-visible), .editor-field:focus-visible, .editor-preview:focus-visible { outline: 2px solid var(--color-focus); outline-offset: -2px; }
  .editor-body { position: relative; }
  /* The field and the lines behind the numbers share all that decides where a line wraps. */
  .editor-text { box-sizing: border-box; margin: 0; border: 0; padding: 12px 16px 12px 64px; overflow-y: auto; scrollbar-gutter: stable; font-family: var(--font-mono); font-size: var(--text-xs); line-height: 21px; letter-spacing: normal; tab-size: 4; white-space: pre-wrap; overflow-wrap: break-word; }
  .editor-field { overflow-anchor: none; display: block; width: 100%; min-height: 360px; resize: vertical; border-radius: 0; background: transparent; color: var(--color-fg); }
  .editor-field[readonly] { color: var(--color-muted); }
  .editor-lines { overflow-anchor: none; position: absolute; inset: 0; overflow: hidden; pointer-events: none; counter-reset: line; }
  .editor-lines div { position: relative; min-height: 21px; counter-increment: line; }
  .editor-lines div::before { content: counter(line); position: absolute; left: -64px; width: 44px; text-align: right; color: var(--color-faint); }
  .editor-lines div::after { content: attr(data-line); visibility: hidden; }
  .editor-preview { min-height: 360px; padding: 16px 20px; overflow-wrap: anywhere; font-size: var(--text-sm); line-height: 1.7; }
  .editor-preview :global(blockquote) { border-left: 2px solid var(--color-line-strong); padding-left: 12px; }
  .editor-preview :global(code) { font-family: var(--font-mono); }
  .editor-preview :global(h1) { font-size: var(--text-xl); }
  .editor-preview :global(h2) { font-size: var(--text-lg); }
  .editor-preview :global(h3) { font-weight: 600; }
  .editor-preview :global(p) { margin: 8px 0; }
  .editor-status { display: flex; align-items: center; gap: 16px; min-height: 26px; padding: 0 12px; border-top: 1px solid var(--color-line); background: var(--color-ink-800); font-family: var(--font-mono); font-size: var(--text-xs); color: var(--color-muted); white-space: nowrap; }
  @media (width < 620px) {
    .editor-lights { gap: 6px; }
    .editor-lights i { width: 9px; height: 9px; }
    .editor-text { padding-left: 16px; }
    .editor-lines, .editor-extra { display: none; }
  }
</style>
