<script lang="ts">
  // The hidden page behind the logo: sheep jump a fence without end. Each sheep is also a button; a poke makes it
  // angrier and it calms down by itself. openSheep() in open.ts mounts this and owns the history entry.
  import { onMount } from 'svelte';
  import { modal } from '../lib/ui/modal';
  import Switch from '../lib/ui/Switch.svelte';
  import SheepFlat from './SheepFlat.svelte';
  import { flock, period, sheepAt } from './jump';
  import { anger, calm, moodAt, moodName, type Mood } from './mood';
  import './sheep.css';

  export let onclose: () => void;

  type Stage = { press(index: number): void; mood(index: number, level: number): void; pause(on: boolean): void; dispose(): void };
  const scenes = import.meta.glob('./scene.ts') as Record<string, () => Promise<{ createSheepStage: (options: { canvas: HTMLCanvasElement; still: boolean; onpress(index: number): void }) => Stage }>>;
  // Sound is a later, optional module: without it there is no switch.
  const sounds = import.meta.glob('./sound.ts') as Record<string, () => Promise<{ setSound?: (on: boolean) => void }>>;
  const hasSound = Object.keys(sounds).length > 0;

  const reduced = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  const wanted = !reduced && Boolean(scenes['./scene.ts']) && webgl2(window.location.search);
  let view: 'scene' | 'flat' = wanted ? 'scene' : 'flat';

  let moods: Mood[] = Array.from({ length: flock }, () => calm);
  let turns: number[] = Array.from({ length: flock }, () => 0); // calm crossings of each sheep since the page opened
  let count = 0;
  let sound = false;
  let announcement = '';
  let canvas: HTMLCanvasElement | undefined;
  let stage: Stage | null = null;

  $: levels = moods.map((mood) => mood.level);
  $: places = reduced ? null : levels.map((level, index) => sheepAt(turns[index] * period(level), index, level));

  // WebGL 2 that is not slow software drawing; `?nowebgl` forces the flat view and `?force` accepts software drawing.
  function webgl2(search: string): boolean {
    const asked = new URLSearchParams(search);
    if (asked.has('nowebgl') || !('WebGL2RenderingContext' in window)) return false;
    try {
      const context = document.createElement('canvas').getContext('webgl2', { failIfMajorPerformanceCaveat: !asked.has('force') });
      context?.getExtension('WEBGL_lose_context')?.loseContext();
      return Boolean(context);
    } catch { return false; }
  }

  function poke(index: number, fromCanvas = false) {
    const next = anger(moods[index], Date.now());
    moods = moods.map((mood, at) => (at === index ? next : mood));
    stage?.mood(index, next.level);
    if (!fromCanvas) stage?.press(index);
    announcement = `Sheep ${index + 1} is ${moodName(next.level)}.`;
  }

  function decay() {
    const now = Date.now();
    moods = moods.map((mood, index) => {
      const next = moodAt(mood, now);
      if (next.level !== mood.level) stage?.mood(index, next.level);
      return next;
    });
  }

  // The count needs the clock: one turn is one crossing, and a sheep is over the fence half a turn after it starts.
  let last = 0;
  function advance(now: number) {
    const dt = Math.min(0.25, Math.max(0, (now - last) / 1000));
    last = now;
    turns = turns.map((turn, index) => turn + dt / period(levels[index]));
    count = turns.reduce((sum, turn, index) => sum + Math.floor(turn + index / flock + 0.5) - Math.floor(index / flock + 0.5), 0);
  }

  async function toggleSound(on: boolean) {
    sound = on;
    const load = sounds['./sound.ts'];
    if (load) (await load()).setSound?.(on);
  }

  onMount(() => {
    let gone = false, frame = 0, counter = 0;
    const running = () => !reduced && !document.hidden;
    const stop = () => { cancelAnimationFrame(frame); clearInterval(counter); frame = 0; counter = 0; };
    const loop = (now: number) => { advance(now); frame = requestAnimationFrame(loop); };
    const start = () => {
      stop();
      if (!running()) return;
      last = performance.now();
      // The flat view is drawn from the clock; the three.js scene has its own loop and only needs the count.
      if (view === 'flat') frame = requestAnimationFrame(loop);
      else counter = window.setInterval(() => advance(performance.now()), 250);
    };
    const visibility = () => { stage?.pause(document.hidden); start(); };

    const decayer = window.setInterval(decay, 1000);
    document.addEventListener('visibilitychange', visibility);
    start();

    // three.js is requested only here, inside the lazy page, and only when the scene is wanted and exists.
    const load = scenes['./scene.ts'];
    if (view === 'scene' && load) {
      load().then(({ createSheepStage }) => {
        if (gone || !canvas) return;
        stage = createSheepStage({ canvas, still: false, onpress: (index) => poke(index, true) });
        levels.forEach((level, index) => stage?.mood(index, level));
        stage.pause(document.hidden);
      }).catch(() => { if (!gone) { view = 'flat'; start(); } });
    }

    return () => {
      gone = true;
      stop();
      clearInterval(decayer);
      document.removeEventListener('visibilitychange', visibility);
      stage?.dispose();
      stage = null;
    };
  });
</script>

<div class="sheep-page" role="dialog" aria-modal="true" aria-labelledby="sheep-title" tabindex="-1" use:modal={{ onescape: onclose }}>
  <header class="sheep-head">
    <h2 class="sheep-title" id="sheep-title">Counting sheep</h2>
    {#if !reduced}<p class="sheep-count">Sheep that jumped: <strong>{count}</strong></p>{/if}
    <div class="sheep-tools">
      {#if hasSound}<label class="sheep-sound">Sound <Switch label="Sound" checked={sound} onchange={toggleSound} /></label>{/if}
      <button type="button" class="sheep-back" data-autofocus on:click={onclose}>Back to work</button>
    </div>
  </header>
  <div class="sheep-stage">
    {#if view === 'scene'}<canvas bind:this={canvas} aria-hidden="true"></canvas>
    {:else}<SheepFlat {levels} {places} onpress={(index) => poke(index, true)} />{/if}
    {#if reduced}<p class="sheep-rest">Motion is reduced, so the sheep stand still and rest.</p>{/if}
  </div>
  <ul class="sheep-flock" aria-label="The sheep">
    {#each levels as level, index}
      <li><button type="button" class="sheep-poke" data-level={level} on:click={() => poke(index)}>Sheep {index + 1}, {moodName(level)}</button></li>
    {/each}
  </ul>
  <p class="sheep-live" role="status" aria-live="polite">{announcement}</p>
</div>
