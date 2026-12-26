<script lang="ts">
  export let title: string;
  export let description = '';
  export let state: 'empty' | 'loading' | 'error' = 'empty';
</script>

<section class="py-12 text-center" role={state === 'error' ? 'alert' : 'status'} aria-busy={state === 'loading' ? true : undefined}>
  <h2 class="text-base font-semibold" class:text-bad={state === 'error'}>{title}</h2>
  {#if description}<p class="mt-1 text-muted">{description}</p>{/if}
  <slot />
</section>
