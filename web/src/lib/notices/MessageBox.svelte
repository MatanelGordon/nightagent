<script context="module" lang="ts">
  import type { Point } from './place';

  // The boxes that are open, where they stand, their step from the place they started at (from), and the number of the one in front.
  const open = new Map<HTMLElement, { at: Point; step: number; from: Point | null }>();
  const sameStart = (a: Point | null, b: Point | null) => (a === null || b === null ? a === b : a.x === b.x && a.y === b.y);
  let front = 0;
</script>

<script lang="ts">
  import { onMount } from 'svelte';
  import { dismiss, pause, resume, stays, type Notice, type Tone } from './index';
  import { clamp, freeStep, home, lastPlace, stepped, view } from './place';
  import './win98.css';

  export let notice: Notice;

  const titles: Record<Tone, string> = { success: 'Done', info: 'Information', warning: 'Warning', error: 'Error' };
  const arrows: Record<string, Point> = { ArrowLeft: { x: -8, y: 0 }, ArrowRight: { x: 8, y: 0 }, ArrowUp: { x: 0, y: -8 }, ArrowDown: { x: 0, y: 8 } };

  let box: HTMLElement;
  let layer = ++front;
  // from: where the box was moved to, or nothing at its usual place. step: how far it stands from there.
  let from: Point | null = null;
  let step = 0;
  // grip: the pointer that drags the box, and where in the box it holds it.
  let grip: (Point & { pointer: number }) | null = null;
  // inside: the box has the focus. before: what had it when it came into the box.
  let inside = false;
  let before: HTMLElement | null = null;

  $: title = titles[notice.tone];
  $: urgent = stays(notice.tone);

  function measure() {
    const seen = view();
    box.style.setProperty('--room-x', `${seen.width}px`);
    box.style.setProperty('--room-y', `${seen.height}px`);
    const size = { width: box.offsetWidth, height: box.offsetHeight };
    return { seen, size, start: from ?? home(size, seen) };
  }

  // The transform moves the box without a new layout of the page.
  function place() {
    const { seen, size, start } = measure();
    const at = clamp(stepped(start, step), size, seen);
    open.set(box, { at, step, from });
    box.style.transform = `translate(${at.x}px, ${at.y}px)`;
  }

  function moveTo(to: Point) {
    from = to;
    step = 0;
    place();
    const at = open.get(box)?.at ?? to;
    from = lastPlace.at = at;
    // The place it really got, and not the one that was asked for: the next box starts there and asks who stands there.
    open.set(box, { at, step, from });
  }

  function grab(event: PointerEvent) {
    const at = open.get(box)?.at;
    if (grip || !at || !event.isPrimary || event.button !== 0 || (event.target as Element).closest('button')) return;
    (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
    grip = { pointer: event.pointerId, x: event.clientX - at.x, y: event.clientY - at.y };
    pause(notice.id);
  }

  function drag(event: PointerEvent) {
    if (grip?.pointer === event.pointerId) moveTo({ x: event.clientX - grip.x, y: event.clientY - grip.y });
  }

  // The browser ends the capture after the release and when it takes the pointer away.
  function drop(event: PointerEvent) {
    if (grip?.pointer !== event.pointerId) return;
    grip = null;
    resume(notice.id);
  }

  function barKey(event: KeyboardEvent) {
    if (event.target !== event.currentTarget) return;
    const by = arrows[event.key];
    const at = open.get(box)?.at;
    if (by && at) {
      const times = event.shiftKey ? 4 : 1;
      moveTo({ x: at.x + times * by.x, y: at.y + times * by.y });
    } else if (event.key === 'Enter') close();
    else return;
    event.preventDefault();
    event.stopPropagation();
  }

  function raise() {
    if (layer !== front) layer = ++front;
  }

  function focusIn(event: FocusEvent) {
    if (inside) return;
    inside = true;
    before = event.relatedTarget instanceof HTMLElement ? event.relatedTarget : null;
    raise();
    pause(notice.id);
  }

  // The focus stays when it moves within the box, and when the person looks at another window for a while.
  function focusOut(event: FocusEvent) {
    if ([event.relatedTarget, document.activeElement].some((node) => node instanceof Node && box.contains(node))) return;
    inside = false;
    resume(notice.id);
  }

  const close = () => dismiss(notice.id);

  // Asked before the box goes: the focus returns to where the person was, for example the field they typed in.
  export function giveFocusBack() {
    if (box.contains(document.activeElement) && before?.isConnected) before.focus({ preventScroll: true });
  }

  onMount(() => {
    from = lastPlace.at;
    const { seen, size, start } = measure();
    const others = [...open.values()];
    step = freeStep(start, size, seen, others.map((other) => other.at), others.filter((other) => sameStart(other.from, from)).map((other) => other.step));
    place();
    // Another text changes the size of the box; a keyboard, a zoom or a turned phone the room it has.
    const observer = new ResizeObserver(place);
    observer.observe(box);
    const events: Array<[EventTarget | null, string]> = [[window, 'resize'], [window.visualViewport, 'resize'], [window.visualViewport, 'scroll']];
    events.forEach(([target, name]) => target?.addEventListener(name, place));
    const mine = box;
    return () => {
      observer.disconnect();
      events.forEach(([target, name]) => target?.removeEventListener(name, place));
      open.delete(mine);
    };
  });
</script>

<div
  bind:this={box}
  class="nt-win98"
  data-notice={notice.id}
  style:z-index={layer}
  role={urgent ? 'alert' : 'status'}
  aria-live={urgent ? 'assertive' : 'polite'}
  aria-labelledby={`${notice.id}-title`}
  on:pointerdown={raise}
  on:pointerenter={() => pause(notice.id)}
  on:pointerleave={() => resume(notice.id)}
  on:focusin={focusIn}
  on:focusout={focusOut}
>
  <!-- A press on the title bar does not take the focus from the field a person types in. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex a11y_no_noninteractive_element_interactions -->
  <div class="title-bar" role="group" tabindex="0" aria-label={`${title}. The arrow keys move this message.`} on:mousedown|preventDefault on:pointerdown={grab} on:pointermove={drag} on:lostpointercapture={drop} on:keydown={barKey}>
    <span id={`${notice.id}-title`} class="title-bar-text">{title}</span>
    <button type="button" aria-label="Dismiss message" title="Dismiss message" on:click={close}><svg width="8" height="7" viewBox="0 0 8 7" shape-rendering="crispEdges" aria-hidden="true"><path d="M0 0h2v1h1v1h2V1h1V0h2v1H7v1H6v1H5v1h1v1h1v1h1v1H6V6H5V5H3v1H2v1H0V6h1V5h1V4h1V3H2V2H1V1H0z" /></svg></button>
  </div>
  <div class="window-body">
    <svg viewBox="0 0 32 32" aria-hidden="true">
      {#if notice.tone === 'error'}
        <circle cx="16" cy="16" r="14" fill="red" stroke="#800000" stroke-width="2" /><path d="m10 10 12 12m0-12L10 22" stroke="#fff" stroke-width="4" />
      {:else if notice.tone === 'warning'}
        <path d="M16 3 30 29H2z" fill="#ff0" stroke="#000" stroke-width="2" stroke-linejoin="round" /><path d="M16 11v9m0 3v3" stroke="#000" stroke-width="3" />
      {:else}
        <path d="M16 2a14 12 0 0 1 4 23l-1 6-6-5A14 12 0 1 1 16 2z" fill="#fff" stroke="#000" /><path d="M16 6v3m0 3v9" stroke="#00f" stroke-width="4" />
      {/if}
    </svg>
    <div class="window-text">
      <p>{notice.text}</p>
      {#if notice.detail}<p>{notice.detail}</p>{/if}
      {#if notice.link}<a href={notice.link.href}>{notice.link.label}</a>{/if}
    </div>
  </div>
  <div class="window-buttons">
    <button type="button" class="default" on:click={close}>OK</button>
    {#if notice.action}<button type="button" on:click={notice.action.run}>{notice.action.label}</button>{/if}
  </div>
</div>
