<script lang="ts">
  import IconButton from '../ui/IconButton.svelte';
  import { dismiss, notices, pause, resume } from './index';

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
<section bind:this={host} class="pointer-events-none fixed right-4 top-16 z-50 flex w-[min(360px,calc(100vw-2rem))] flex-col gap-2" aria-label="Notices">
  {#each $notices as notice (notice.id)}
    <div
      class="float pointer-events-auto flex items-start gap-3 px-3 py-2"
      role={notice.tone === 'error' ? 'alert' : 'status'}
      on:mouseenter={() => pause(notice.id)}
      on:mouseleave={() => resume(notice.id)}
      on:focusin={(event) => focusIn(notice.id, event)}
      on:focusout={(event) => focusOut(notice.id, event)}
    >
      <i class={`dot mt-1.5 ${notice.tone === 'error' ? 'bg-bad' : notice.tone === 'success' ? 'bg-ok' : 'bg-info'}`} aria-hidden="true"></i>
      <div class="min-w-0 flex-1">
        <p>{notice.text}</p>
        {#if notice.detail}<p class="mt-0.5 text-[12px] text-muted">{notice.detail}</p>{/if}
        {#if notice.link || notice.action}
          <div class="mt-1.5 flex flex-wrap gap-3 text-[12px]">
            {#if notice.link}<a class="text-info hover:underline" href={notice.link.href}>{notice.link.label}</a>{/if}
            {#if notice.action}<button class="text-info hover:underline" type="button" on:click={notice.action.run}>{notice.action.label}</button>{/if}
          </div>
        {/if}
      </div>
      <IconButton label="Dismiss message" icon="x" onclick={() => dismiss(notice.id)} />
    </div>
  {/each}
</section>
