<script lang="ts">
  // The Moon home: little moons as real buttons, the orbit scene behind them (only in the orbit view), or the plain list.
  import { onDestroy, onMount, tick } from 'svelte';
  import { logoPress } from '../lib/ui/logo-press';
  import { anyLayer } from '../lib/ui/modal';
  import type { LookID, MoonFacts, MoonPage, MoonPageID, MoonWord, Stage } from './contracts';
  import { moonOptions, saveOptions } from './options';
  import { iconSvg } from './scene/icons';
  import { listen } from './scene/input';
  import { levelOf, stoneOf as paint } from './scene/palette';
  import { readTuning } from './scene/tuning';
  import { posterOf, renderMode, sceneSeam, testHook, unavailable } from './support';
  import './home.css';

  export let pages: MoonPage[];
  export let facts: MoonFacts;
  export let covered: boolean;
  export let onopen: (id: MoonPageID) => void;
  export let onwarm: (id: MoonPageID) => void;
  export let ongear: () => void;
  export let onlogo: (() => void) | null; // a click: the main page, which is this one
  export let onsheep: () => void | Promise<void> = () => undefined; // a double-click, a long press or Shift+Enter
  export let asleep = false; // another page (the sheep) covers the window and draws by itself

  type View = 'loading' | 'orbit' | 'plain';
  let view: View = 'plain'; // what a screen reader and a browser without scripts' graphics meet
  // While the stage is on its way the moons stand in the plain list, where they can be seen and used. One that is there
  // within a moment shows no list before it, and until then no moon can have the focus (home.css).
  const moment = 400; // ms
  let listed = false;
  let reason: string | null = null;
  let root: HTMLElement | undefined;
  let canvas: HTMLCanvasElement | undefined;
  let gear: HTMLButtonElement | undefined;
  let sky = 0; // one canvas for each stage: a canvas whose context was given back cannot be used again
  let hidden = document.hidden;
  let stage: Stage | null = null;
  let front: MoonPageID | null = null;
  let hot: MoonPageID | null = null;
  let mounted = false, building = 0, lostAt = -Infinity;
  let wanted = new AbortController(); // of the stage that is there or on its way
  const buttons: Partial<Record<MoonPageID, HTMLButtonElement>> = {};
  const marks = { live: 'running now', needs: 'needs you' };

  $: look = $moonOptions.look;
  $: level = levelOf($moonOptions.colour[look], look);
  $: poster = posterOf(look);
  $: help = [facts.online === false ? 'Service offline.' : '', view === 'loading' && listed ? 'The 3D view is loading.' : reason].filter(Boolean).join(' ');
  $: stones = Object.fromEntries(pages.map((page) => [page.id, paint(page.stone, level)])) as Record<MoonPageID, string>;
  $: if (mounted) stage?.pause(covered || hidden || asleep);
  $: if (mounted) void stage?.setLook(look).catch(() => undefined);
  $: if (mounted) stage?.tune(readTuning(location.search, $moonOptions));
  $: rebuildKey = `${$moonOptions.plain}|${$moonOptions.still}|${pages.map((page) => page.id).join()}`;
  $: if (mounted) void build(rebuildKey);

  const systemStill = typeof matchMedia === 'function' ? matchMedia('(prefers-reduced-motion: reduce)') : null;
  let systemReduced = systemStill?.matches ?? false;
  const still = () => $moonOptions.still ?? systemStill?.matches ?? false;
  $: motionless = $moonOptions.still ?? systemReduced;

  export function depart(id: MoonPageID | null, seconds?: number): void { stage?.depart(id, seconds); }
  export function arrive(seconds?: number): void { stage?.arrive(seconds); }
  export function release(): void { stage?.release(); }
  export function focusMoon(id: MoonPageID | null): void { focusOn((id && buttons[id]) || gear); }
  // The list may be longer than the window, so it scrolls to what has the focus. The 3D view never scrolls.
  function focusOn(button: HTMLButtonElement | undefined): void { button?.focus({ preventScroll: view === 'orbit' }); }
  export function stoneOf(id: MoonPageID): string { return stones[id] ?? paint('ice', level); }

  const plain = (why: string | null) => { view = 'plain'; listed = true; reason = why; };

  async function build(_key: string): Promise<void> {
    const turn = ++building;
    wanted.abort();
    wanted = new AbortController();
    const { signal } = wanted;
    const old = stage;
    stage = null;
    testHook({ stage });
    front = hot = null;
    await old?.dispose();
    if (turn !== building || !root) return;
    const mode = renderMode(location.search, $moonOptions);
    if (reason && mode.mode === 'orbit') return plain(reason);
    if (mode.mode === 'plain') return plain(mode.reason);
    sky += 1;
    view = 'loading';
    // A list that is there stays, and a moon with the focus is not taken away.
    listed ||= Object.values(buttons).includes(document.activeElement as HTMLButtonElement);
    setTimeout(() => { if (turn === building && view === 'loading') listed = true; }, moment);
    await tick();
    try {
      const create = await sceneSeam.load();
      if (!create) return turn === building ? plain(unavailable) : undefined;
      if (turn !== building || !canvas) return;
      const words: MoonWord[] = pages.flatMap((page) => buttons[page.id]
        ? [{ id: page.id, ring: page.ring, icon: page.icon, stone: page.stone, element: buttons[page.id] as HTMLButtonElement }] : []);
      const next = await create({
        canvas, room: root, words, look, tuning: readTuning(location.search, $moonOptions), still: still(),
        force: new URLSearchParams(location.search).has('force'), signal,
        onfront: (id) => { front = id; },
        onhot: (id) => { hot = id; if (id) onwarm(id); },
        onslow
      });
      if (turn !== building) return void next.dispose();
      stage = next;
      testHook({ stage });
      if (covered || hidden || asleep) stage.pause(true);
      if (look !== $moonOptions.look) void stage.setLook($moonOptions.look).catch(() => undefined);
      view = 'orbit';
      listed = false;
      root.scrollTop = 0;
      bringFocused(document.activeElement);
    } catch (error) {
      console.warn('[moon] The 3D view could not start.', error);
      if (turn === building) plain('The 3D view could not start, so this is the plain view.');
    }
  }

  // A lost context is often a driver that restarted or a computer that woke up: one more chance a minute.
  // With ?force slow graphics are accepted, so only a lost context counts.
  function onslow(why: string, lost = false): void {
    if (!lost && new URLSearchParams(location.search).has('force')) return;
    if (lost && performance.now() - lostAt > 60_000) lostAt = performance.now(); else reason = why;
    void build(`slow${building}`);
  }

  const wordOf = (target: EventTarget | null): MoonPageID | null => ((target as Element | null)?.closest?.('[data-moon]') as HTMLElement | null)?.dataset.moon as MoonPageID | undefined ?? null;
  const inStill = (target: EventTarget | null) => Boolean((target as Element | null)?.closest?.('[data-still]'));
  let pressed: MoonPageID | null = null, letGo: ReturnType<typeof setTimeout> | undefined;
  // Where moons are close, the scene says which one is under the pointer, so what lights up is what opens.
  const under = (event: MouseEvent): MoonPageID | null => (inStill(event.target) ? null : stage?.at(event.clientX, event.clientY)) ?? wordOf(event.target);

  function click(event: MouseEvent): void {
    if (root?.dataset.dragged !== undefined) return;
    const id = event.detail ? pressed ?? under(event) : wordOf(event.target); // detail 0: the keyboard or a script
    pressed = null;
    if (id) onopen(id);
  }
  function move(event: PointerEvent): void {
    if (event.pointerType === 'mouse') { if (inStill(event.target)) stage?.point(null); else stage?.point(event.clientX, event.clientY); }
  }
  function down(event: PointerEvent): void {
    if (!event.isPrimary) return;
    pressed = under(event);
    if (event.pointerType === 'mouse') return;
    clearTimeout(letGo);
    if (pressed) onwarm(pressed);
    stage?.press(pressed);
  }
  function up(event: PointerEvent): void {
    if (event.pointerType !== 'mouse' && event.isPrimary) letGo = setTimeout(() => { if (!covered) stage?.press(null); }, 600);
  }
  function focusIn(event: FocusEvent): void {
    const id = wordOf(event.target);
    if (!id) return;
    onwarm(id);
    bringFocused(event.target);
  }
  // The moon that the keyboard is on comes to the front.
  function bringFocused(target: EventTarget | null): void {
    const id = wordOf(target);
    let visible = false;
    try { visible = (target as Element).matches(':focus-visible'); } catch { visible = false; }
    if (id && visible) stage?.focus(id);
  }

  function typing(target: EventTarget | null): boolean {
    const element = target as HTMLElement | null;
    return Boolean(element?.isContentEditable || element?.closest?.('input, textarea, select, [contenteditable=""], [contenteditable="true"]'));
  }
  function keys(event: KeyboardEvent): void {
    if (event.ctrlKey || event.metaKey || event.altKey || covered || typing(event.target) || anyLayer()) return;
    if (event.key === '1' || event.key === '2' || event.key === '3') return saveOptions({ look: Number(event.key) as LookID });
    const all = pages.map((page) => buttons[page.id]).filter((button): button is HTMLButtonElement => Boolean(button));
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    const onWord = at >= 0;
    if (!onWord && document.activeElement !== document.body) return;
    const step = ({ ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 } as Record<string, number>)[event.key];
    let next: number | null = null;
    if (step) {
      const current = all.findIndex((button) => button.dataset.moon === front);
      next = at < 0 ? Math.max(0, current) : (at + step + all.length) % all.length;
    } else if (onWord && event.key === 'Home') next = 0;
    else if (onWord && event.key === 'End') next = all.length - 1;
    if (next === null || !all.length) return;
    event.preventDefault();
    focusOn(all[next]);
  }

  let unlisten = () => undefined as void;
  const changed = () => { systemReduced = systemStill?.matches ?? false; if ($moonOptions.still === null) void build(`motion${building}`); };
  onMount(() => {
    mounted = true;
    unlisten = listen(root as HTMLElement, { stage: () => stage, active: () => view === 'orbit' && !covered, nudges: () => $moonOptions.nudge && !still() });
    systemStill?.addEventListener?.('change', changed);
    void build(rebuildKey);
  });
  onDestroy(() => {
    building += 1; mounted = false;
    wanted.abort();
    clearTimeout(letGo);
    unlisten();
    systemStill?.removeEventListener?.('change', changed);
    const last = stage;
    stage = null;
    testHook({ stage });
    void last?.dispose();
  });
</script>

<svelte:window on:keydown={keys} />
<svelte:document on:visibilitychange={() => { hidden = document.hidden; }} />

<!-- svelte-ignore a11y-no-static-element-interactions a11y-click-events-have-key-events -->
<div
  class="moon-home" data-view={view} data-list={view === 'plain' || listed ? '' : undefined} data-look={look} data-motion={motionless ? 'still' : 'on'} data-hot={hot ? '' : undefined}
  data-stones={level === 'off' ? undefined : ''} {...(covered ? { inert: true } : {})} bind:this={root}
  on:click={click} on:pointermove={move} on:pointerleave={() => stage?.point(null)} on:pointerdown={down} on:pointerup={up} on:pointercancel={up}
  on:focusin={focusIn} on:focusout={() => stage?.focus(null)}
>
  <div class="moon-poster" aria-hidden="true" style={poster ? `--picture:url(${poster})` : undefined}></div>
  {#if view !== 'plain'}{#key sky}<canvas class="moon-sky" aria-hidden="true" bind:this={canvas}></canvas>{/key}{/if}
  <header class="moon-top">
    <!-- A page that covers the home has the one h1 of the document. -->
    <svelte:element this={covered ? 'p' : 'h1'} class="moon-logo">
      {#if onlogo}<button type="button" data-still aria-current={covered ? undefined : 'page'} use:logoPress={{ go: onlogo, sheep: onsheep }} on:click|stopPropagation>NightAgent</button>{:else}NightAgent{/if}
    </svelte:element>
  </header>
  <nav aria-label="Pages" class="moon-words">
    <ul>
      {#each pages as page (page.id)}
        {@const fact = facts.pages[page.id]}
        <li style={`--stone:${stones[page.id]}`}>
          <button type="button" class="word" class:front={front === page.id} class:hot={hot === page.id} data-moon={page.id} bind:this={buttons[page.id]}>
            <span class="word-moon" style={poster ? `--picture:url(${poster})` : undefined}>{@html iconSvg(page.icon)}</span>
            <span class="word-name">{page.label}{#if fact?.mark}<i class="mark mark-{fact.mark}" aria-hidden="true"></i><span class="sr-only"> ({marks[fact.mark]})</span>{/if}</span>
            <span class="word-hint">{#if page.tabs.length}<span class="word-views">{page.tabs.map((tab) => tab.label).join(' · ')}</span>{' '}{/if}{#if fact?.hint}<span class="word-now">{fact.hint}</span>{/if}</span>
          </button>
        </li>
      {/each}
    </ul>
  </nav>
  {#if help}<p class="moon-help" role="status">{help}</p>{/if}
  <button type="button" class="moon-gear" data-still bind:this={gear} on:click|stopPropagation={ongear}>
    <svg class="i" viewBox="0 0 24 24" width="24" height="24" aria-hidden="true"><circle cx="12" cy="12" r="3.2" /><path d="M12 2.8v2.4M12 18.8v2.4M2.8 12h2.4M18.8 12h2.4M5.5 5.5l1.7 1.7M16.8 16.8l1.7 1.7M5.5 18.5l1.7-1.7M16.8 7.2l1.7-1.7" /></svg>
    <span class="sr-only">Settings</span>
  </button>
</div>

<style>
  /* The tabs of a grouped moon stand on a line of their own above its news. */
  .word-views, .word-now { display: block; }
  .word-views { color: var(--color-fg); font-weight: 500; }
</style>
