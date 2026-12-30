<script lang="ts">
  import IconButton from '../ui/IconButton.svelte';
  import { dismiss, noticeLift, notices, pause, resume } from './index';

  let host: HTMLElement;

  function keydown(event: KeyboardEvent) {
    if (event.key !== 'Escape' || !host?.contains(document.activeElement)) return;
    const newest = $notices[0];
    if (newest) dismiss(newest.id);
  }

  function focusIn(id: string, event: FocusEvent) {
    if (!event.currentTarget || (event.currentTarget as HTMLElement).contains(event.relatedTarget as Node)) return;
    pause(id);
  }

  function focusOut(id: string, event: FocusEvent) {
    if (!event.currentTarget || (event.currentTarget as HTMLElement).contains(event.relatedTarget as Node)) return;
    resume(id);
  }
</script>

<svelte:window on:keydown={keydown} />
<!-- The host stands at the bottom centre of the content, clear of the controls in its corners (the zoom of a
     flow is bottom left), and above phone navigation. Its z-index keeps sheets and Ask in front.
     A question covers it, so a question says itself why its answer failed (the error of Dialog). -->
<section bind:this={host} style:--notice-lift={`${$noticeLift}px`} class="pointer-events-none fixed mb-[var(--notice-lift)] bottom-[calc(5rem+env(safe-area-inset-bottom))] left-4 z-50 flex max-h-[calc(100dvh-9rem-env(safe-area-inset-bottom)-var(--notice-lift))] w-[calc(100vw-2rem)] flex-col gap-2 overflow-y-auto overscroll-contain tab:bottom-4 tab:left-[calc(50%+2rem)] tab:-translate-x-1/2 tab:max-h-[calc(100dvh-5rem-var(--notice-lift))] tab:w-[min(360px,calc(100vw-6rem))] desk:left-[calc(50%+116px)] desk:w-[360px]" aria-label="Notices">
  {#each $notices as notice (notice.id)}
    <div
      class="float pointer-events-auto flex items-start gap-3 px-3 py-2"
      role={notice.tone === 'error' ? 'alert' : 'status'}
      on:mouseenter={() => pause(notice.id)}
      on:mouseleave={() => resume(notice.id)}
      on:focusin={(event) => focusIn(notice.id, event)}
      on:focusout={(event) => focusOut(notice.id, event)}
    >
      <i class={`dot mt-1.5 ${notice.tone === 'error' ? 'bg-bad' : notice.tone === 'success' ? 'bg-ok' : 'bg-faint'}`} aria-hidden="true"></i>
      <div class="min-w-0 flex-1">
        <p>{notice.text}</p>
        {#if notice.detail}<p class="mt-0.5 text-xs text-muted">{notice.detail}</p>{/if}
        {#if notice.link || notice.action}
          <div class="mt-1.5 flex flex-wrap gap-3 text-xs">
            {#if notice.link}<a class="link" href={notice.link.href}>{notice.link.label}</a>{/if}
            {#if notice.action}<button class="link" type="button" on:click={notice.action.run}>{notice.action.label}</button>{/if}
          </div>
        {/if}
      </div>
      <IconButton label="Dismiss message" icon="x" onclick={() => dismiss(notice.id)} />
    </div>
  {/each}
</section>
