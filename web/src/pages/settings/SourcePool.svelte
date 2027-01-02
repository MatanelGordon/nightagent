<script lang="ts">
  import { clock, relative } from '../../lib/format';
  import type { SourcePool, SourcePoolClass } from '../../lib/sources/types';

  // pool is the state of the connections of an SFTP source. Other kinds have none, and then nothing is drawn.
  export let pool: SourcePool | undefined = undefined;
  // A read-only source never opens a write connection, and the row says so instead of counting them.
  export let readOnly = false;

  const classes = [['read', 'Read'], ['write', 'Write'], ['health', 'Health']] as const;
  // The service leaves a time out that was never set; year 1 is the same said by an older one.
  const isSet = (value?: string): value is string => !!value && !value.startsWith('0001-');

  // What is open beside the ones in use, so that three idle connections do not read as none.
  const open = (part: SourcePoolClass): number => part.in_use + part.idle;
  function extras(part: SourcePoolClass): string {
    return [
      open(part) ? `${part.idle} idle` : 'none open',
      part.limited_to !== undefined && part.limited_to < part.size ? `limited to ${part.limited_to}` : '',
      part.reconnecting ? `${part.reconnecting} reconnecting` : '',
      part.waiting ? `${part.waiting} waiting` : ''
    ].map((text) => (text ? `, ${text}` : '')).join('');
  }
  // The class says it itself: the health connection gives way to reads and writes at a server that allows too few, so it is "limited to 0".
  // Only the pool state tells "not connected yet" and "down"; a state that is ok or limited with no connection open says "none open".
  function healthWord(state: string, part: SourcePoolClass): string {
    if (open(part)) return `OK, ${part.in_use ? `${part.in_use} in use` : `${part.idle} idle`}`;
    if (part.reconnecting) return 'reconnecting';
    if (state === 'idle') return 'not connected yet';
    if (state === 'down') return 'down';
    return part.limited_to !== undefined ? `limited to ${part.limited_to}` : 'none open';
  }
  function lineOf(state: SourcePool): string {
    return [
      `Read ${state.read.in_use} of ${state.read.size} in use${extras(state.read)}`,
      readOnly ? 'Write not used (read only)' : `Write ${state.write.in_use} of ${state.write.size} in use${extras(state.write)}`,
      `Health ${healthWord(state.state, state.health)}`
    ].join(' · ');
  }
  // One text is said once, with the classes it belongs to.
  function errorsOf(state: SourcePool): Array<{ text: string; labels: string[]; at?: string }> {
    const found: Array<{ text: string; labels: string[]; at?: string }> = [];
    for (const [key, label] of classes) {
      if (readOnly && key === 'write') continue;
      const part = state[key];
      if (!part.last_error) continue;
      const same = found.find((item) => item.text === part.last_error);
      if (same) same.labels.push(label);
      else found.push({ text: part.last_error, labels: [label], at: isSet(part.last_error_at) ? part.last_error_at : undefined });
    }
    return found;
  }
  function retryOf(state: SourcePool): string {
    const times = classes.map(([key]) => state[key].retry_at).filter(isSet).sort();
    return times.length ? clock(times[0]) : '';
  }

  $: retry = pool ? retryOf(pool) : '';
  $: errors = pool ? errorsOf(pool) : [];
</script>

{#if pool}<div class="mt-2 min-w-0 text-xs" data-pool={pool.state}>
  <p class="break-words text-muted"><span class="text-fg">Connections</span>{' '}{lineOf(pool)}</p>
  {#if pool.state === 'down'}<p class="mt-1 text-bad">No connection works.{#if retry}{' '}It connects again at {retry}.{/if}</p>
  {:else if pool.state === 'limited'}<p class="mt-1 text-warn">The server allows fewer connections than are set here.{#if retry}{' '}It connects again at {retry}.{/if}</p>
  {:else if pool.state === 'idle'}<p class="mt-1 text-muted">No connection is open yet.{#if retry}{' '}It connects again at {retry}.{/if}</p>
  {:else if retry}<p class="mt-1 text-muted">It connects again at {retry}.</p>{/if}
  {#each errors as item (item.text)}<p class={`mt-1 break-words ${pool.state === 'ok' ? 'text-muted' : 'text-bad'}`}>{item.labels.join(', ')}: {item.text}{#if item.at}{' '}<span class="text-faint">({relative(item.at)})</span>{/if}</p>{/each}
</div>{/if}
