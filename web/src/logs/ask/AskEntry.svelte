<script lang="ts">
  import type { ChatEntry, LookupNode } from './contracts';
  import { answerHTML } from './markdown';

  export let entry: ChatEntry;
  export let onrow: (id: number) => void = () => undefined;
  export let onquery: (sql: string, action: 'editor' | 'run' | 'list') => void = () => undefined;

  $: recommended = new Set(entry.recommended.map(query => query.sql));
  $: html = answerHTML(entry.text, entry.shown, entry.earlier, recommended);

  function rowLinks(node: HTMLElement) {
    const clicked = (event: MouseEvent) => {
      const target = (event.target as HTMLElement).closest<HTMLElement>('[data-chat-row]');
      if (target) onrow(Number(target.dataset.chatRow));
    };
    node.addEventListener('click', clicked);
    return { destroy: () => node.removeEventListener('click', clicked) };
  }

  const value = (item: unknown) => item === null || item === undefined ? '' : String(item);
</script>

<li class:opacity-60={entry.earlier} class="chat-entry">
  <div class="mt-5 flex justify-end"><p class="chat-question max-w-[85%] rounded-panel rounded-br-tight bg-ink-700 px-3 py-2 text-[14px] text-fg">{entry.question}</p></div>
  {#if entry.lookups.length}
    <ol class="chat-steps mt-4 list-none p-0" aria-label="What the model looked up">
      {#each entry.lookups as lookup}
        <li class="chat-step">
          <details class="group">
            <summary class="flex min-h-8 cursor-pointer list-none items-center gap-2 rounded-ctl px-2 text-[12.5px] text-muted hover:bg-ink-700 hover:text-fg"><span class="text-faint transition-transform group-open:rotate-90" aria-hidden="true">›</span><span>{lookup.summary}</span></summary>
            {#if lookup.sql}<pre class="chat-code ml-7 overflow-x-auto rounded-ctl border border-line bg-ink-950 p-3 font-mono text-[11.5px]">{lookup.sql}</pre>{/if}
            {#each lookup.nodes as node}
              {#if node.type === 'code'}<pre class="chat-code ml-7 overflow-x-auto rounded-ctl border border-line bg-ink-950 p-3 font-mono text-[11.5px]">{node.text}</pre>
              {:else}<div class="ml-7 overflow-x-auto"><table class="font-mono text-[11.5px]"><thead><tr>{#each node.columns as column}<th class="p-1 text-left text-faint">{column}</th>{/each}</tr></thead><tbody>{#each node.rows as row}<tr>{#each row as cell}<td class="border-t border-line/60 p-1">{value(cell)}</td>{/each}</tr>{/each}</tbody></table></div>{/if}
            {/each}
          </details>
        </li>
      {/each}
    </ol>
  {/if}
  <div class="chat-answer mt-3 space-y-2.5 text-[14px] leading-relaxed text-fg [&_code]:rounded-tight [&_code]:bg-ink-950 [&_code]:px-1 [&_code]:font-mono [&_li]:ml-5 [&_ol]:list-decimal [&_p]:my-2 [&_ul]:list-disc" aria-busy={entry.running} use:rowLinks>{@html html}</div>
  {#if entry.recommended.length}
    <div class="chat-queries mt-3 space-y-2">
      {#each entry.recommended as query}
        <div class="chat-query rounded-ctl border border-line p-2" data-chat-query={query.sql}>
          <pre class="chat-code overflow-x-auto bg-ink-950 p-2 font-mono text-[11.5px]">{query.sql}</pre>
          {#if query.problem}<p class="chat-problem text-bad">This query has an error: {query.problem}</p>{/if}
          {#if query.result}<div class="overflow-x-auto"><table class="font-mono text-[11.5px]"><thead><tr>{#each query.result.columns as column}<th class="p-1 text-left text-faint">{column}</th>{/each}</tr></thead><tbody>{#each query.result.rows as row}<tr>{#each row as cell}<td class="border-t border-line/60 p-1">{value(cell)}</td>{/each}</tr>{/each}</tbody></table></div>{/if}
          <div class="flex flex-wrap"><button type="button" class="btn-quiet h-7" data-chat="open-sql" on:click={() => onquery(query.sql, 'editor')}>Open in editor</button><button type="button" class="btn-quiet h-7" data-chat="run-sql" on:click={() => onquery(query.sql, 'run')}>Run</button><button type="button" class="btn-quiet h-7" data-chat="list-sql" on:click={() => onquery(query.sql, 'list')}>Show in list</button></div>
        </div>
      {/each}
    </div>
  {/if}
  <p class="chat-problem mt-2 text-bad" role="status" hidden={!entry.problem}>{entry.problem}{#if entry.settings}{' '}<a class="text-info hover:underline" href="#settings/models">Open LLM models</a>{/if}</p>
  <p class="chat-usage mt-3 text-[11.5px] text-faint">{entry.usage}</p>
</li>
