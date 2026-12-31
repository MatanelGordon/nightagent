<script lang="ts">
  import { beforeUpdate } from 'svelte';
  import { anyLayer } from '../ui/modal';
  import { dismiss, notices, stays } from './index';
  import MessageBox from './MessageBox.svelte';

  let host: HTMLElement;
  let boxes: Record<string, MessageBox | null> = {};
  // What answers Escape itself or may hold a text: the messages wait until the focus has left it.
  const own = 'input, textarea, select, [contenteditable], [role="textbox"], [role="menu"], [role="listbox"], details[open], [aria-modal="true"]';

  // Escape closes the message that has the focus, or the newest error or warning when nothing else is open. A message
  // that goes by itself leaves Escape to the page. The app mounts this before its pages, so in capture it is asked
  // before a page or a drawer that would close as well.
  function keydown(event: KeyboardEvent) {
    if (event.key !== 'Escape') return;
    const target = event.target instanceof Element ? event.target : null;
    const inside = !!target && host.contains(target);
    if (!inside && (anyLayer() || target?.closest(own))) return;
    const id = inside ? target.closest<HTMLElement>('[data-notice]')?.dataset.notice : $notices.find((notice) => stays(notice.tone))?.id;
    if (!id) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    dismiss(id);
  }

  // However a message ends: closed, out of time, or resolved by the page.
  beforeUpdate(() => {
    const open = new Set($notices.map((notice) => notice.id));
    for (const [id, box] of Object.entries(boxes)) if (!open.has(id)) box?.giveFocusBack();
  });

  // The end of the body: nothing of the page can hold the messages, cut them off or lie on them.
  function portal(node: HTMLElement) {
    document.body.append(node);
    return { destroy() { node.remove(); } };
  }
</script>

<svelte:window on:keydown|capture={keydown} />
<!-- No size of its own, so it covers nothing. The newest message is the last one and lies on top. -->
<section bind:this={host} use:portal class="fixed left-0 top-0 z-[1000]" aria-label="Notices">
  {#each [...$notices].reverse() as notice (notice.id)}
    <MessageBox bind:this={boxes[notice.id]} {notice} />
  {/each}
</section>
