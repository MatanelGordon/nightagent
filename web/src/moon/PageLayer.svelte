<script lang="ts">
  // The layer a page of the app stands in. It is not a <dialog> and not aria-modal: messages, dropped files and the
  // sticky parts of the pages expect the page to be the document (plan 2.3). The inert home behind it is the trap.
  import { navigateHash } from '../lib/router';
  import Icon from '../lib/ui/Icon.svelte';
  import IconButton from '../lib/ui/IconButton.svelte';
  import { logoPress } from '../lib/ui/logo-press';
  import Tabs from '../lib/ui/Tabs.svelte';
  import { hashOfPlace } from './address';
  import type { Place } from './contracts';
  import { allMoons } from './registry';

  export let place: Place;
  /** The name of the moon, or of the place that has none (Settings). */
  export let label: string;
  /** The name of what is shown. Another one than label makes it a page below that moon. */
  export let current: string;
  export let stone: string;
  export let phase: 'home' | 'opening' | 'page' | 'closing';
  export let onhome: () => void;
  /** A double-click, a long press or Shift+Enter on the logo. */
  export let onsheep: () => void | Promise<void>;
  /** The height of the line in the slot "risk", for pages that fill the window. */
  export let banner = 0;

  let layer: HTMLElement;
  let title: HTMLElement;
  export function focusTitle(): void { title.focus({ preventScroll: true }); }
  export function element(): HTMLElement { return layer; }

  // Runs has the tabs of the real Prompts page; a second bar would say the same twice.
  $: tabs = place.page === 'history' ? allMoons.find((moon) => moon.id === 'history')?.tabs ?? [] : [];
  $: top = hashOfPlace({ page: place.page, tab: null });

  function choose(id: string) {
    const tab = tabs.find((item) => item.id === id);
    if (tab && tab.hash !== window.location.hash) navigateHash(tab.hash);
  }
</script>

<div bind:this={layer} class="moon-page" class:moving={phase === 'opening' || phase === 'closing'} role="region" aria-labelledby="moon-page-title" tabindex="-1" data-moon-page={place.page} style:--stone={stone || null} style:--banner={`${banner}px`}>
  <header class="moon-page-head">
    <button type="button" class="moon-page-logo" aria-label="NightAgent" title="NightAgent" use:logoPress={{ go: onhome, sheep: onsheep }}>
      <span class="grid size-8 place-items-center rounded-[max(0px,calc(var(--radius-panel)-1px))] border border-accent/35 bg-accent/15 text-fg"><Icon name="moon-mark" size="size-5" /></span>
      <span class="hidden font-display text-base font-bold tracking-tight desk:inline" aria-hidden="true">NightAgent</span>
    </button>
    <IconButton label="Back to the moon" icon="back" onclick={onhome} />
    <p id="moon-page-title" class="moon-page-title" tabindex="-1" bind:this={title}>
      {#if current !== label && top}<a class="link" href={top}>{label}</a> <span class="moon-page-slash" aria-hidden="true">/</span> {/if}<span class="moon-page-current">{current}</span>
    </p>
    {#if tabs.length}<Tabs label="History views" value={place.tab ?? ''} tabs={tabs.map((tab) => ({ value: tab.id, label: tab.label }))} onchange={choose} />{/if}
  </header>
  <slot name="risk" />
  <main id="main" class="page-container" tabindex="-1">
    <slot />
  </main>
</div>
