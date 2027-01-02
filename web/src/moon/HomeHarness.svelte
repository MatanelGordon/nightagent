<script lang="ts">
  import type { MoonFacts, MoonPage, MoonPageID } from './contracts';
  import { log } from './harness';

  export let pages: MoonPage[];
  export let facts: MoonFacts;
  export let covered: boolean;
  export let onopen: (id: MoonPageID) => void;
  export let onwarm: (id: MoonPageID) => void;
  export let ongear: () => void;
  export let onlogo: (() => void) | null;
  export let onsheep: (() => void) | undefined = undefined;
  export let asleep = false;

  export const depart = (id: MoonPageID | null): void => { log.push(`depart ${id}`); };
  export const arrive = (): void => { log.push('arrive'); };
  export const release = (): void => { log.push('release'); };
  export const stoneOf = (id: MoonPageID): string => `stone-${id}`;
  export function focusMoon(id: MoonPageID | null): void {
    log.push(`focus ${id}`);
    document.querySelector<HTMLElement>(`[data-moon="${id}"]`)?.focus();
  }
</script>

<div inert={covered} data-asleep={asleep} data-running={facts.running} data-logo={!!onlogo} data-sheep={!!onsheep}>
  {#each pages as page (page.id)}
    <button type="button" data-moon={page.id} on:mouseenter={() => onwarm(page.id)} on:click={() => onopen(page.id)}>{page.label}</button>
  {/each}
  <button type="button" on:click={ongear}>Gear</button>
</div>
