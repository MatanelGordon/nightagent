<script lang="ts">
  // Skeleton of the Moon home: the frozen interface (plan 3.5). The scene, the views and the keys come next.
  import type { MoonFacts, MoonPage, MoonPageID } from './contracts';

  export let pages: MoonPage[];
  export let facts: MoonFacts;
  export let covered: boolean;
  export let onopen: (id: MoonPageID) => void;
  export let onwarm: (id: MoonPageID) => void;
  export let ongear: () => void;
  export let onlogo: (() => void) | null;

  export function depart(id: MoonPageID | null, seconds?: number): void { void id; void seconds; }
  export function arrive(seconds?: number): void { void seconds; }
  export function release(): void {}
  export function focusMoon(id: MoonPageID | null): void {
    if (id) root?.querySelector<HTMLElement>(`[data-moon="${id}"]`)?.focus();
  }
  export function stoneOf(id: MoonPageID): string {
    return pages.find((page) => page.id === id)?.stone ?? 'ice';
  }

  let root: HTMLElement | undefined;
</script>

<div class="moon-home" data-view="plain" inert={covered} bind:this={root}>
  {#if onlogo}<button type="button" class="moon-logo" on:click={onlogo}>NightAgent</button>{/if}
  {#each pages as page (page.id)}
    <button type="button" data-moon={page.id} on:click={() => onopen(page.id)} on:mouseenter={() => onwarm(page.id)} on:focus={() => onwarm(page.id)}>{page.label}{facts.pages[page.id]?.hint ? ` ${facts.pages[page.id]?.hint}` : ''}</button>
  {/each}
  <button type="button" class="moon-gear" on:click={ongear}>Settings</button>
</div>
