<script lang="ts">
  // Moon mode: the home with its moons, and the real pages of the app in a layer over it. It gives the pages what
  // App.svelte and Shell.svelte give them in the classic interface. The address is the truth: every way in and out
  // is a change of the hash, so the guards of unsaved work ask here as they do there.
  import { flushSync, onDestroy, onMount, tick } from 'svelte';
  // Before the listeners below: what is unsaved is asked about before anything here hears of the new address.
  import { stepTaken } from '../lib/ui/leave-guard';
  import { pages as appPages } from '../App.svelte';
  import { onRequestFailed } from '../lib/api';
  import NoticeHost from '../lib/notices/NoticeHost.svelte';
  import { readStatus } from '../lib/page-reads';
  import { createHashRouter, parseHash, settingsAddress, type Route } from '../lib/router';
  import { createPageView } from '../lib/router/page-view';
  import { browserTitle } from '../lib/router/title';
  import { showSheep } from '../lib/show-sheep';
  import Button from '../lib/ui/Button.svelte';
  import Empty from '../lib/ui/Empty.svelte';
  import IconSprite from '../lib/ui/IconSprite.svelte';
  import { anyLayer } from '../lib/ui/modal';
  import { installUILog } from '../lib/uilog';
  import { words } from '../lib/words';
  import { isReportList, moonAddress, placeOfHash, readPlace } from './address';
  import type { MoonFacts, MoonPageID, Place } from './contracts';
  import { moonFacts } from './facts';
  import Home from './Home.svelte';
  import { moonOptions } from './options';
  import PageLayer from './PageLayer.svelte';
  import ReportsList from './pages/ReportsList.svelte';
  import { moonsFor } from './registry';
  import { readTuning } from './scene/tuning';
  import { testHook } from './support';
  import GearPanel from './ui/GearPanel.svelte';
  import { createTransmission, type Transmission } from './ui/transmission';
  import TransmissionFrame from './ui/TransmissionFrame.svelte';

  // Three seams for the tests: the pages of the app, the home, and the transmission.
  export let loaders: typeof appPages = appPages;
  export let homeView: typeof Home = Home;
  export let transmissionOf: typeof createTransmission = createTransmission;

  type Phase = 'home' | 'opening' | 'page' | 'closing';
  // With reduced motion a page fades in and out, and there is no transmission.
  const fadeSeconds = 0.18;
  const moons = moonsFor(loaders);

  // ---- the address ----
  // An address without a hash (?ui=moon&page=runs&tab=queue) is read once; from then on the hash decides.
  // at is where the browser is, as this knows it.
  let at = { search: window.location.search, hash: window.location.hash };
  const start = readPlace(window.location);
  write(start?.place ?? null, start?.hash ?? '');

  function write(next: Place | null, hash = window.location.hash, marks: Record<string, unknown> = {}) {
    const { pathname, search } = window.location;
    window.history.replaceState({ ...window.history.state, ...marks }, '', moonAddress({ pathname, search, hash }, next));
    at = { search: window.location.search, hash: window.location.hash };
  }

  // place is where the address leads; seen is the place whose page is shown, which follows when the page is there.
  let place: Place | null = start?.place ?? null;
  let seen: Place | null = place;
  let phase: Phase = place ? 'page' : 'home';
  // arrived: the page of this opening has come. Without it nothing of a page is mounted.
  let arrived = false;
  // listed: that page is the list of reports, which is not in the map of pages.
  let listed = false;
  let wantsFocus = false;
  let marking = false;
  let goingHome = false;
  let turn = 0;
  let visit = 0;
  let home: Home | undefined;
  let layer: PageLayer | undefined;
  let fading: Animation | undefined;
  let effect: Transmission | undefined;
  let travelled = false;
  let gearOpen = false;

  const view = createPageView(loaders, parseHash(window.location.hash));
  const router = createHashRouter(window, shown);

  // The router tells this of every address, the empty one of the home as well: that one has no page to fetch.
  async function shown(route: Route) {
    if (!place) return tick();
    const mine = ++visit;
    // #reports is an address of Moon mode only: a view of History, so the route is the one of Runs.
    const list = isReportList(route.hash);
    await view.show(list ? parseHash('#runs') : route);
    if (mine !== visit || !place) return;
    seen = place;
    listed = list;
    arrived = true;
    await tick();
    focusTitle();
  }

  // Pages read the address themselves, and would read the empty one as Prompts. So the page goes here, at once, before
  // a listener of its own or the router hears of the change (added before any page is mounted, and capturing).
  function hashChanged() {
    const next = placeOfHash(window.location.hash);
    write(next, window.location.hash, marking && next ? { nightagentMoon: { hash: window.location.hash, length: window.history.length } } : {});
    marking = false;
    goingHome = false;
    place = next;
    if (next && (phase === 'home' || phase === 'closing')) void enter(next);
    else if (!next && (phase === 'page' || phase === 'opening')) leave();
  }

  // ---- in and out ----
  const moonOf = (at: Place | null): MoonPageID | null => moons.find((moon) => moon.id === at?.page)?.id ?? null;

  function open(hash: string) {
    if (phase !== 'home' || marking) return;
    marking = true;
    window.location.hash = hash;
  }

  // Not every browser gives a pressed button the focus, so the panel may not know where to return it.
  async function closeGear() {
    gearOpen = false;
    await tick();
    if (phase === 'home') home?.focusMoon(null);
  }

  async function enter(next: Place) {
    const mine = ++turn;
    seen = next;
    arrived = false;
    wantsFocus = true;
    phase = 'opening';
    gearOpen = false;
    const moving = !still(), pace = paceNow();
    const seconds = !moving ? fadeSeconds : travelled ? pace.later : pace.first;
    travelled = true;
    home?.depart(moonOf(next), seconds);
    await tick();
    if (mine !== turn || !layer) return;
    const box = layer.element();
    box.focus({ preventScroll: true });
    if (!await travel('open', box, moving, seconds) || mine !== turn) return;
    // At rest the window scrolls again, from where the page has scrolled the layer meanwhile.
    const top = box.scrollTop;
    phase = 'page';
    await tick();
    rest();
    if (top) window.scrollTo(0, top);
    focusTitle();
  }

  function leave() {
    const mine = ++turn;
    visit++;
    const box = layer?.element(), top = window.scrollY;
    flushSync(() => { arrived = false; wantsFocus = false; phase = 'closing'; });
    if (box) box.scrollTop = top;
    void close(mine, box);
  }

  async function close(mine: number, box: HTMLElement | undefined) {
    const from = moonOf(seen), moving = !still(), seconds = moving ? paceNow().close : fadeSeconds;
    home?.arrive(seconds);
    if (box && !await travel('close', box, moving, seconds)) return;
    if (mine !== turn) return;
    phase = 'home';
    seen = null;
    await tick();
    rest();
    // The next page has a layer of its own.
    effect = undefined;
    testHook({ transmission: null });
    home?.release();
    home?.focusMoon(from);
  }

  const still = () => $moonOptions.still ?? (typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches);
  const paceNow = () => readTuning(window.location.search, $moonOptions).pace;

  // The way in or out. False when it was turned around before its end.
  async function travel(way: 'open' | 'close', box: HTMLElement, moving: boolean, seconds: number): Promise<boolean> {
    if (!moving) {
      effect?.reset();
      await fade(box, way === 'open' ? 1 : 0);
      return true;
    }
    fading?.cancel();
    fading = undefined;
    effect ??= transmissionOf(box, { reduced: still });
    testHook({ transmission: effect });
    const done = effect[way](seconds);
    unseen();
    return done;
  }

  // Nothing is drawn in a hidden tab, so no animation would end there.
  function unseen() {
    if (document.hidden && (phase === 'opening' || phase === 'closing')) effect?.finish();
  }

  // Takes every animation away: the layer is plain document flow again.
  function rest() {
    fading?.cancel();
    fading = undefined;
    effect?.reset();
  }

  // Ends after its time, also where nothing is drawn (a hidden tab). A fade that is turned around goes on from where it is.
  async function fade(box: HTMLElement, to: 0 | 1) {
    const from = fading || to === 0 ? getComputedStyle(box).opacity || '1' : '0';
    const before = fading;
    fading = box.animate?.([{ opacity: from }, { opacity: to }], { duration: fadeSeconds * 1000, easing: 'ease-out', fill: 'both' });
    before?.cancel();
    await new Promise((done) => setTimeout(done, fadeSeconds * 1000));
  }

  // The title takes the focus once the layer is at rest and its page is there, unless the person was quicker.
  function focusTitle() {
    if (!wantsFocus || !arrived || phase !== 'page' || !layer) return;
    wantsFocus = false;
    const active = document.activeElement;
    if (!active || active === document.body || active === layer.element()) layer.focusTitle();
  }

  // Whether the entry before this one is the home. A page that adds an entry leaves the mark out, as Settings does on a
  // phone. Should one copy it, the mark still counts only for the entry it was written for: that one has its address,
  // or a page has replaced the address and the history is as long as it was.
  // The entry of the sheep is a copy of the one of its page, which is what lies before it (Forward can lead back there).
  function fromHome(): boolean {
    if (window.history.state?.nightagentSheep) return false;
    const mark = window.history.state?.nightagentMoon as { hash: string; length: number } | undefined;
    return !!mark && (mark.hash === window.location.hash || mark.length === window.history.length);
  }

  // The button, Escape and the browser's Back all end in the same change of the address.
  function goHome() {
    if (goingHome || phase === 'home' || phase === 'closing') return;
    if (fromHome()) {
      // A second press before the browser has gone back would leave the app.
      goingHome = true;
      window.history.back();
    } else window.location.hash = '';
  }

  // A guard may undo the step, and no hashchange comes here then. The browser has gone back by now in any case.
  function stepped() {
    goingHome = false;
    const from = at;
    at = { search: window.location.search, hash: window.location.hash };
    if (from.search !== at.search && from.hash !== at.hash) stepTaken();
  }

  // A listener of a page may be added after this one, so what it does with the key is known only after the event.
  function keydown(event: KeyboardEvent) {
    if (event.key !== 'Escape' || event.repeat || event.isComposing) return;
    const taken = anyLayer() || ownsEscape(event.target);
    setTimeout(() => { if (!taken && !event.defaultPrevented) goHome(); }, 0);
  }

  function ownsEscape(target: EventTarget | null): boolean {
    if (!(target instanceof Element)) return false;
    if (target.closest('[role="menu"], [role="listbox"], details[open], .monaco-editor')) return true;
    return target instanceof HTMLInputElement && (target.type === 'search' || target.getAttribute('role') === 'searchbox') && target.value !== '';
  }

  window.addEventListener('hashchange', hashChanged, { capture: true });
  window.addEventListener('popstate', stepped);
  window.addEventListener('keydown', keydown);
  document.addEventListener('visibilitychange', unseen);
  onDestroy(() => {
    turn++;
    visit++;
    rest();
    testHook({ transmission: null });
    document.removeEventListener('visibilitychange', unseen);
    window.removeEventListener('hashchange', hashChanged, { capture: true });
    window.removeEventListener('popstate', stepped);
    window.removeEventListener('keydown', keydown);
  });

  // The page is fetched while the person is still aiming. One that fails says so when it is opened.
  function warm(id: MoonPageID) {
    const route = moons.find((moon) => moon.id === id)?.route as keyof typeof loaders | undefined;
    if (route) loaders[route]().catch(() => undefined);
  }

  // ---- the status: what the moons say, the line about the Data folder, and the time zone of every page ----
  let facts: MoonFacts = moonFacts(null);
  // Kept over a failed read, so the warning does not go and come back.
  let atRisk = false;
  let riskHeight = 0;

  onMount(() => {
    const uninstallUILog = installUILog(onRequestFailed);
    router.start();
    let stopped = false;
    let timer: number | undefined;
    async function poll() {
      if (!document.hidden) {
        try {
          const next = await readStatus();
          if (stopped) return;
          facts = moonFacts(next);
          atRisk = facts.atRisk;
        } catch {
          if (stopped) return;
          facts = { ...moonFacts(null), atRisk, online: false };
        }
      }
      if (!stopped) timer = window.setTimeout(poll, 1_500);
    }
    void poll();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      router.stop();
      view.stop();
      uninstallUILog();
    };
  });

  // ---- the sheep page ----
  // The home stops drawing while the sheep cover the window, so two scenes never run at once.
  let asleep = false;
  function openSheep() {
    const mark = window.history.state?.nightagentMoon;
    const counted = mark?.length === window.history.length;
    // Their entry makes the history one longer and stays ahead after they close, so the mark of the page below is
    // written again with the new length. Otherwise fromHome would not know a page that has replaced its address.
    function remark() {
      const state = window.history.state;
      if (state?.nightagentSheep) window.addEventListener('popstate', remark, { once: true }); // the step back is still coming
      else if (state?.nightagentMoon?.hash === mark.hash) window.history.replaceState({ ...state, nightagentMoon: { ...mark, length: window.history.length } }, '');
    }
    return showSheep((on) => {
      asleep = on;
      if (!on && counted) remark();
    });
  }

  // ---- names ----
  function nameOf(route: Route, moon: string): string {
    const { run, step, tab } = route.params;
    if (route.id === 'night') return `${run} · ${words.runSummary}`;
    if (route.id === 'run' || route.id === 'logs-run') return run;
    if (['step', 'report', 'page', 'logs-step'].includes(route.id)) return step;
    if (route.id === 'prompts' && tab === 'add') return 'Add a prompt';
    return ['schedule-new', 'schedule', 'schedule-edit', 'not-found'].includes(route.id) ? route.title : moon;
  }

  $: route = $view.route;
  $: label = moons.find((moon) => moon.id === seen?.page)?.label ?? (seen?.page === 'settings' ? words.settings : 'Page not found');
  $: current = arrived ? nameOf(route, label) : label;
  $: document.title = !seen ? 'NightAgent' : arrived && !listed ? browserTitle(route) : `${listed && arrived ? 'Reports' : label} · NightAgent`;
  // At opening the home is there: a moon was pressed. With a direct address it comes with the first render.
  $: stoneMoon = moonOf(seen);
  $: stone = home && stoneMoon ? home.stoneOf(stoneMoon) : '';
</script>

<IconSprite />
<NoticeHost />
<div class="moon-app" data-phase={phase} style:--stone={stone || null}>
  <div class="moon-behind" inert={phase !== 'home'}>
    <svelte:component this={homeView} bind:this={home} pages={moons} {facts} covered={phase === 'page'} {asleep} onopen={(id) => open(moons.find((moon) => moon.id === id)?.hash ?? '')} onwarm={warm} ongear={() => { gearOpen = true; }} onlogo={goHome} onsheep={openSheep} />
  </div>
  {#if seen}
    <PageLayer bind:this={layer} place={seen} {label} {current} {stone} {phase} banner={riskHeight} onhome={goHome} onsheep={openSheep}>
      <svelte:fragment slot="risk">
        <div bind:offsetHeight={riskHeight}>
        {#if facts.online === false}<p role="status" class="border-b border-bad/40 bg-bad/10 px-4 py-2 text-sm text-bad">Service offline</p>{/if}
        {#if atRisk}<p role="status" data-risk class="border-b border-bad/40 bg-bad/10 px-4 py-2 text-sm text-bad">The Data folder is outside the volume. Its files are lost when the container is made again. <a class="link underline" href={settingsAddress('folders')}>Folders &amp; history</a></p>{/if}
        </div>
      </svelte:fragment>
      {#if arrived}
        {#if $view.failed}
          <!-- No reload by itself: it would lose what the person has not saved. -->
          <Empty state="error" title="This page could not load" description="NightAgent was updated, or the connection was lost.">
            <div class="mt-4"><Button label="Reload the page" variant="primary" onclick={() => window.location.reload()} /></div>
          </Empty>
        {:else if listed}
          <ReportsList />
        {:else if route.id === 'schedule' || route.id === 'schedule-edit'}
          {#key route.hash}
            <svelte:component this={$view.page} title={route.title} />
          {/key}
        {:else}
          <svelte:component this={$view.page} title={route.title} />
        {/if}
      {/if}
    </PageLayer>
    {#if $view.slow}
      <p class="float fixed left-1/2 top-16 z-40 -translate-x-1/2 px-3 py-2 text-sm" role="status">Loading {$view.slow}…</p>
    {/if}
  {/if}
  <TransmissionFrame />
</div>
<GearPanel open={gearOpen} onclose={closeGear} onall={() => open('#settings')} />
