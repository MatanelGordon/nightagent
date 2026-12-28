<script lang="ts">
  import Icon from './Icon.svelte';

  export let items: { label: string; href: string }[] = [];
  export let current: string;
</script>

<nav aria-label="Breadcrumb" class="flex min-w-0 items-center gap-1">
  {#each items as item}
    <a class="link inline-flex shrink-0 items-center justify-center max-tab:min-h-11 max-tab:min-w-11" href={item.href} aria-label={`Back to ${item.label}`}>{item.label}</a>
    <Icon name="chevron-right" size="size-3.5 flex-none text-faint" />
  {/each}
  <span aria-current="page" class="truncate text-base font-semibold" data-page-title>{current}</span>
</nav>
