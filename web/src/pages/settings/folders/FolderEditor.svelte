<script lang="ts">
  import { tick } from 'svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Segmented from '../../../lib/ui/Segmented.svelte';
  import { isFullPath, lastName, type FolderText } from './folder-utils';

  export let folder: FolderText;
  export let value: string;
  export let saved: string;
  export let path: string;
  export let data: string;
  // Why no other place can be chosen, or ''.
  export let onlyInside = '';
  export let onvalue: (value: string) => void;
  export let onbrowse: () => void;

  type Mode = 'in' | 'out' | 'off';
  const modeOf = (text: string): Mode => text === '' && folder.optional ? 'off' : isFullPath(text) || folder.key === 'share' ? 'out' : 'in';
  let mode = modeOf(value);
  // Browse and Undo change the value from outside. Typing keeps the field that is open until it is left.
  let typed = value;
  $: if (value !== typed) { typed = value; mode = modeOf(value); }
  $: options = [
    { value: 'in', label: 'Inside the Data folder' },
    { value: 'out', label: 'Somewhere else', disabled: !!onlyInside },
    ...(folder.optional ? [{ value: 'off', label: 'Not used' }] : [])
  ];
  let input: HTMLInputElement | undefined;

  function set(next: string) { typed = next; onvalue(next); }
  function type(next: string) {
    if (mode === 'in' && isFullPath(next)) mode = 'out';
    set(next);
  }
  async function choose(next: string) {
    if (next === mode) return;
    mode = next as Mode;
    set(mode === 'off' ? '' : mode === 'out' ? path || data : saved && !isFullPath(saved) ? saved : folder.key === 'archive' ? 'history' : folder.key);
    await tick();
    input?.focus();
  }
  function focus(node: HTMLInputElement) { node.focus(); }
</script>

<div class="mt-3 rounded-ctl border border-line-strong bg-ink-850 p-3">
  {#if folder.key !== 'share'}<div class="[&_.seg-item]:whitespace-nowrap [&_.seg]:flex-wrap"><Segmented label={`Where ${folder.name} is`} value={mode} {options} onchange={choose} /></div>{#if onlyInside}<p class="help mt-2">{onlyInside}</p>{/if}{/if}
  {#if mode !== 'off'}
    <label class="label mt-3 block" for={`folder-${folder.key}`}>{mode === 'in' ? 'Folder name' : 'Full path'}</label>
    <div class="mt-1 flex items-center gap-2">
      <div class="flex min-w-0 flex-1">
        {#if mode === 'in'}<span class="flex flex-none items-center rounded-l-ctl border border-r-0 border-line-strong bg-ink-800 px-2 font-mono text-[12px] text-faint" title={`${data}/`}>…/{lastName(data)}/</span>{/if}
        <input bind:this={input} use:focus id={`folder-${folder.key}`} class={`input min-w-0 font-mono ${mode === 'in' ? 'rounded-l-none' : ''}`} value={typed} spellcheck="false" autocomplete="off" on:input={(event) => type(event.currentTarget.value)} on:change={() => mode = modeOf(typed)}>
      </div>
      <button type="button" class="btn flex-none" on:click={onbrowse}><Icon name="folder" />Browse</button>
    </div>
  {/if}
  {#if value !== saved}<button type="button" class="btn-quiet -ml-2.5 mt-2" on:click={() => onvalue(saved)}>Undo this change</button>{/if}
</div>
