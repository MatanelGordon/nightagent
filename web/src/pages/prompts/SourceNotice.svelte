<script lang="ts">
  import { tick } from 'svelte';
  // The state of the source on screen, for Waiting and for Add a prompt: where it is and how old its list is,
  // that it is being read, or why it has no list.
  import { sourceLabel, sourcePlace, type SourceBlock } from '../../lib/queue';
  import { notify, resolve, resolveLoadsOnDestroy } from '../../lib/notices';
  import type { Source } from '../../lib/sources';
  import Empty from '../../lib/ui/Empty.svelte';
  import { relative, duration } from '../../lib/format';

  export let sources: Source[];
  export let id = '';
  export let block: SourceBlock = '';
  export let listed = false;
  export let loading = false;
  export let error = '';
  export let errorCode = '';
  export let onrefresh: () => Promise<void> | void = () => undefined;
  const pageActive = resolveLoadsOnDestroy(() => `waiting:${id}`);

  // asking is the source that Refresh or Try again reads now. The page also reads on its own every few seconds;
  // that must not take the button away from under the pointer.
  let asking: string | null = null;
  let actions: HTMLElement[] = [];
  let feedbackState = '';
  let feedbackKey = '';

  $: {
    const key = `load:waiting:${id}`;
    const nextFeedback = `${listed}:${error}`;
    if (key !== feedbackKey || nextFeedback !== feedbackState) {
      if (feedbackKey && feedbackKey !== key) resolve(feedbackKey);
      feedbackKey = key;
      feedbackState = nextFeedback;
      if (listed && error) notify({ tone: 'error', text: `${label || 'The location'} could not be updated`, detail: error, key, action: { label: 'Try again', run: () => void refresh() } });
      else if (!error) resolve(key);
    }
  }

  async function refresh() {
    if (asking === id) return;
    const asked = id;
    asking = asked;
    try { await onrefresh(); }
    finally { if (pageActive() && asking === asked) asking = null; }
    if (!pageActive()) return;
    await tick();
    // Refresh and Try again take each other's place, and the focus goes along.
    if (document.activeElement === document.body) actions.find((button) => button?.isConnected)?.focus();
  }

  $: source = sources.find((item) => id === '' ? item.builtin : item.id === id);
  $: label = source ? sourceLabel(id, sources) : id;
  $: place = source ? sourcePlace(source, 'inbox') : '';
  $: status = source?.status;
  // A list read within the last minute is fresh: its age is said only once it is older than that.
  const old = (at: string) => Date.now() - new Date(at).getTime() >= 60_000;
  $: reason = ((errorCode === 'source_unavailable' && status?.last_error) || error).replace(/\.\s*$/, '');

  const files = (count: number) => `${count} ${count === 1 ? 'file' : 'files'}`;
</script>

{#if block}
  <Empty
    title={block === 'all-off' ? 'Every location is switched off' : block === 'off' ? `${label} is switched off` : `${label} is no longer set up`}
    description={block === 'gone' ? 'Its prompts stay where they are. Pick another location.' : block === 'off' ? 'Switch it on to see its drafts, or pick another location.' : 'Switch one on to see its drafts.'}
  ><a class="btn mt-4" href="#settings/sources">Open Settings</a></Empty>
{:else}
  <p class="help mt-2 flex flex-wrap items-center gap-x-1.5 gap-y-1">
    {#if place}<span>{place.startsWith('s3://') ? 'Bucket' : 'Folder'} <span class="break-all font-mono text-muted">{place}</span></span>{/if}
    {#if listed && status?.listed_at && old(status.listed_at)}<span>{place ? '· ' : ''}listed {relative(status.listed_at)}</span>{/if}
    {#if !error}<button bind:this={actions[0]} type="button" class="link aria-disabled:opacity-50" aria-disabled={asking === id} on:click={refresh}>{asking === id ? 'Refreshing…' : 'Refresh'}</button>{/if}
    {#if status?.health === 'slow'}<span class="text-warn">· slow{status.last_read_ms !== undefined ? `, the last read took ${duration(status.last_read_ms)}` : ''}</span>{/if}
  </p>
  {#if error && !listed}
    <div class="mt-3 rounded-panel border border-bad/40 bg-bad/10 px-4 py-3" role="alert">
      <p class="font-medium text-bad">{label} cannot be {errorCode === 'source_unavailable' ? 'reached' : 'read'} now.</p>
      <p class="mt-1 text-xs">{reason}.{#if status?.last_read_at}{' '}Last read {relative(status.last_read_at)}{#if status.waiting !== undefined}, with {files(status.waiting)} waiting{/if}.{/if} The files are safe there; the other locations still work.</p>
      <div class="mt-3 flex flex-wrap gap-2"><button bind:this={actions[1]} type="button" class="btn aria-disabled:opacity-50" aria-disabled={asking === id} on:click={refresh}>{asking === id ? 'Trying…' : 'Try again'}</button><a class="btn-quiet" href="#settings/sources">Open Settings</a></div>
    </div>
  {:else if loading && !listed}
    <p class="py-10 text-center text-muted" role="status">Reading {label}… NightAgent waits at most {source?.timeout || '30s'}.</p>
  {/if}
{/if}
