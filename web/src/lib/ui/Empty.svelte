<script lang="ts">
  export let title: string;
  export let description = '';
</script>

<section class="py-12 text-center" role="status">
  <h2 class="text-[15px] font-semibold">{title}</h2>
  {#if description}<p class="mt-1 text-muted">{description}</p>{/if}
  <slot />
</section>
