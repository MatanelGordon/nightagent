<script lang="ts">
  // The flat night: a fence and the flock drawn in SVG. It is also what a browser without WebGL 2, a low-power
  // device or a person who asked for less motion gets. `places` is null when the sheep stand still in a row.
  import { flock, type Place } from './jump';
  import { moodLook } from './mood';

  export let levels: number[];
  export let places: Place[] | null;
  export let onpress: (index: number) => void = () => undefined;

  const width = 320, ground = 150, lift = 64;
  $: row = Array.from({ length: flock }, (_, index) => ({ index, ...pose(index, places?.[index] ?? null) }));
  $: looks = levels.map(moodLook);

  // A sheep runs from x = 1 on the right to x = -1 on the left and stands on the ground at y = 0.
  function pose(index: number, place: Place | null) {
    if (!place) return { x: 40 + (index * (width - 80)) / (flock - 1), y: ground, squash: 1 };
    return { x: width / 2 - place.x * 170, y: ground - place.y * lift, squash: place.squash };
  }
</script>

<svg class="sheep-flat" viewBox="0 0 {width} 180" preserveAspectRatio="xMidYMax meet" role="img" aria-label="Sheep jumping a fence under the moon">
  <circle cx="276" cy="32" r="14" fill="var(--color-fg)" opacity="0.9" />
  <line x1="0" y1={ground} x2={width} y2={ground} stroke="var(--color-line-strong)" stroke-width="2" />
  <g stroke="var(--color-muted)" stroke-width="4" stroke-linecap="round">
    <line x1="146" y1={ground} x2="146" y2="92" /><line x1="174" y1={ground} x2="174" y2="92" />
    <line x1="138" y1="104" x2="182" y2="104" /><line x1="138" y1="124" x2="182" y2="124" />
  </g>
  {#each row as sheep (sheep.index)}
    {@const look = looks[sheep.index]}
    {@const eye = places ? look.eye : 'closed'}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -- the buttons beside the scene are the keyboard way -->
    <g class="sheep-hit" aria-hidden="true" transform="translate({sheep.x} {sheep.y}) scale(1 {sheep.squash})" on:click={() => onpress(sheep.index)}>
      <g stroke="var(--color-ink-600)" stroke-width="3" stroke-linecap="round"><line x1="-11" y1="-10" x2="-11" y2="0" /><line x1="11" y1="-10" x2="11" y2="0" /></g>
      <ellipse cx="0" cy="-22" rx="22" ry="15" fill={look.wool} stroke="var(--color-ink-600)" stroke-width="1.5" />
      <circle cx="-23" cy="-26" r="9" fill="var(--color-ink-800)" stroke="var(--color-ink-600)" stroke-width="1.5" />
      {#if eye === 'closed'}<path d="M-30 -27 q3 3 6 0" fill="none" stroke="var(--color-fg)" stroke-width="1.5" stroke-linecap="round" />
      {:else if eye === 'half'}<path d="M-30 -27 h6" stroke="var(--color-fg)" stroke-width="1.5" stroke-linecap="round" />
      {:else}<circle cx="-27" cy="-27" r={eye === 'wide' ? 3 : 2} fill="var(--color-fg)" />{/if}
      {#if look.brow > 0}<line x1="-31" y1={-32 + look.brow * 3} x2="-22" y2={-32 - look.brow * 3} stroke="var(--color-fg)" stroke-width="2" stroke-linecap="round" />{/if}
    </g>
  {/each}
</svg>
