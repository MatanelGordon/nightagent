<script lang="ts">
  import { plural } from '../../lib/format';
  import Segmented from '../../lib/ui/Segmented.svelte';

  export let body = '';
  export let readOnly = false;
  export let view: 'write' | 'preview' = 'write';
  export let onedit: (value: string) => void = () => undefined;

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

<div class="flex items-center justify-between gap-3"><Segmented label="Editor view" value={view} options={[{ value: 'write', label: 'Write' }, { value: 'preview', label: 'Preview' }]} onchange={(next) => view = next as typeof view} /><span class="font-mono text-xs text-faint">Markdown · {plural(body.split(/\r?\n/).length, 'line')}</span></div>
{#if view === 'write'}<label class="block"><span class="sr-only">Prompt text</span><textarea class="input min-h-[360px] resize-y bg-ink-950 py-3 font-mono text-xs leading-[1.75]" readonly={readOnly} value={body} on:input={(event) => onedit(event.currentTarget.value)} aria-label="Prompt text"></textarea></label>{:else}<section class="min-h-[360px] rounded-panel border border-line bg-ink-800 px-5 py-4 text-sm leading-[1.7] [&_blockquote]:border-l-2 [&_blockquote]:border-line-strong [&_blockquote]:pl-3 [&_code]:font-mono [&_h1]:text-xl [&_h2]:text-lg [&_h3]:font-semibold [&_p]:my-2" aria-label="Markdown preview">{@html markdown(body)}</section>{/if}
