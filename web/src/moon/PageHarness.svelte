<script lang="ts">
  import { onMount } from 'svelte';
  import { guardLeave } from '../lib/ui/leave-guard';
  import Dialog from '../lib/ui/Dialog.svelte';
  import { log, stub } from './harness';

  export let title: string;
  let open = false;

  onMount(() => {
    const unguard = guardLeave({ blocks: () => stub.dirty, ask: (go) => { stub.asked += 1; stub.go = go; } });
    const heard = () => { log.push(`page heard "${window.location.hash}"`); };
    window.addEventListener('hashchange', heard, { capture: true });
    return () => {
      unguard();
      window.removeEventListener('hashchange', heard, { capture: true });
      log.push('page destroyed');
    };
  });
</script>

<section data-testid="stub-page">
  <h1>{title}</h1>
  <input aria-label="Draft" />
  <input type="search" aria-label="Search" />
  <div role="menu"><button type="button">in a menu</button></div>
  <div role="listbox"><button type="button">in a listbox</button></div>
  <details open><summary>More</summary><button type="button">in details</button></details>
  <div class="monaco-editor"><button type="button">in an editor</button></div>
  <button type="button" on:click={() => open = true}>Open a dialog</button>
  {#if open}<Dialog title="Inner" cancel="Keep" confirm="Go" onclose={() => open = false} onconfirm={() => open = false}>Inner</Dialog>{/if}
</section>
