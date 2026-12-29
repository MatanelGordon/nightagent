<script lang="ts">
  import { onMount } from 'svelte';
  import { requestJSON } from '../../../lib/api';
  import Empty from '../../../lib/ui/Empty.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import IconButton from '../../../lib/ui/IconButton.svelte';
  import { modal } from '../../../lib/ui/modal';
  import type { BrowseView } from './types';

  export let name: string;
  export let path: string;
  export let onuse: (path: string, data: string) => void;
  export let onclose: () => void;

  let view: BrowseView | null = null;
  let error = '';
  let loading = false;
  let naming = false;
  let fresh = '';
  let freshError = '';
  let creating = false;
  let asked = 0;
  $: title = /folder$/i.test(name) ? `Choose the ${name}` : `Choose the ${name} folder`;
  $: below = view ? view.path.slice(view.place.length).split('/').filter(Boolean) : [];
  $: crumbs = view ? [{ label: view.place, path: view.place }, ...below.map((label, index) => ({ label, path: `${view!.place.replace(/\/$/, '')}/${below.slice(0, index + 1).join('/')}` }))] : [];

  const text = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);
  async function open(next: string) {
    const turn = ++asked;
    loading = true;
    naming = false;
    try {
      const found = await requestJSON<BrowseView>(`fs/dirs?path=${encodeURIComponent(next)}`);
      if (turn !== asked) return true;
      view = found;
      error = '';
    } catch (reason) {
      if (turn !== asked) return true;
      error = text(reason);
      return false;
    } finally { if (turn === asked) loading = false; }
    return true;
  }
  async function create() {
    const label = fresh.trim();
    if (!view || !label || label.startsWith('.') || label.includes('/')) { freshError = 'Use a name without a slash that does not begin with a dot.'; return; }
    creating = true;
    freshError = '';
    try {
      const made = await requestJSON<{ path: string }>('fs/dirs', { method: 'POST', body: { path: `${view.path.replace(/\/$/, '')}/${label}` } });
      await open(made.path);
    } catch (reason) { freshError = text(reason); }
    finally { creating = false; }
  }
  function startNaming() { naming = true; fresh = ''; freshError = ''; }
  function focus(node: HTMLElement) { node.focus(); }
  // A path that the picker may not show opens the Data folder instead.
  onMount(async () => { if (!await open(path) && path) await open(''); });
</script>

<div class="fixed inset-0 z-[60] grid place-items-center overflow-y-auto bg-black/60 p-4">
  <div use:modal={{ onescape: onclose }} class="float w-full max-w-[620px] p-4 outline-none" role="dialog" aria-modal="true" aria-labelledby="folder-picker-title" tabindex="-1">
    <div class="flex items-center justify-between gap-2"><h2 id="folder-picker-title" class="heading">{title}</h2><IconButton label="Close" icon="x" onclick={onclose} /></div>
    {#if view}
      <div class="mt-2 flex flex-wrap gap-2" role="group" aria-label="Places">{#each view.places as place}<button type="button" class="chip" aria-pressed={place.path === view.place} on:click={() => open(place.path)}>{place.name}</button>{/each}</div>
      <nav class="mt-2 flex min-h-9 max-tab:min-h-11 flex-wrap items-center font-mono text-xs" aria-label="Path">{#each crumbs as crumb, index}{#if index}<span class="text-faint">/</span>{/if}{#if index === crumbs.length - 1}<b class="break-all px-1 font-medium" aria-current="location">{crumb.label}</b>{:else}<button type="button" class="min-h-9 max-tab:min-h-11 break-all rounded-ctl px-1 text-muted hover:text-fg" on:click={() => open(crumb.path)}>{crumb.label}</button>{/if}{/each}</nav>
      <ul class="mt-1 h-[264px] divide-y divide-line/60 overflow-y-auto rounded-ctl border border-line bg-ink-950" aria-label="Folders" aria-busy={loading}>
        {#each view.folders as folder (folder.path)}<li><button type="button" class="flex min-h-9 max-tab:min-h-11 w-full items-center gap-2 px-3 text-left hover:bg-ink-700" on:click={() => open(folder.path)}><Icon name="folder" /><span class="min-w-0 flex-1 truncate font-mono text-xs">{folder.name}</span>{#if !folder.writable}<span class="text-xs text-faint">read-only</span>{/if}<Icon name="chevron-right" size="size-3.5" /></button></li>
        {:else}<li class="px-3 py-8 text-center text-muted">No folders in here.</li>{/each}
      </ul>
      <p class="help mt-2">{view.more ? 'Too many to show them all. Type the path instead. ' : ''}Only folders are shown. Hidden folders, links and system folders are left out.</p>
      {#if naming}<form class="mt-3 flex gap-2" on:submit|preventDefault={create}><input class="input min-w-0 flex-1 font-mono" aria-label="Name of the new folder" placeholder="Name of the new folder" bind:value={fresh} use:focus aria-invalid={freshError ? 'true' : undefined}><button type="submit" class="btn" disabled={creating}>Create</button><button type="button" class="btn-quiet" on:click={() => naming = false}>Cancel</button></form>
        {#if freshError}<p class="mt-1 text-xs text-bad" role="alert">{freshError}</p>{/if}{/if}
    {:else if loading}<Empty title="Loading folders…" state="loading" />{/if}
    {#if error}<p class="mt-2 text-xs text-bad" role="alert">{error}</p>{/if}
    <div class="mt-4 flex flex-wrap items-center gap-2"><button type="button" class="btn" disabled={!view?.writable || naming} on:click={startNaming}><Icon name="plus" />New folder</button><span class="flex-1"></span><button type="button" class="btn-quiet" on:click={onclose}>Cancel</button><button type="button" class="btn-primary" disabled={!view || loading} on:click={() => view && onuse(view.path, view.places[0]?.path ?? '')}>Use this folder</button></div>
    {#if view}<p class="mt-2 break-all text-right font-mono text-xs text-faint">{view.path}{#if !view.writable}{' '}<span class="font-sans text-warn">· NightAgent cannot write here</span>{/if}</p>{/if}
  </div>
</div>
